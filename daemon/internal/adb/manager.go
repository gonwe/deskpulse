package adb

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/config"
)

const (
	AndroidPackage  = "io.github.deskpulse.app"
	AndroidActivity = AndroidPackage + "/.MainActivity"
)

type Device struct {
	Addr        string `json:"addr"`
	TransportID string `json:"transport_id"`
	Serial      string `json:"serial"`
	Model       string `json:"model"`
	IsUSB       bool   `json:"is_usb"`
}

type Status struct {
	Available   bool     `json:"available"`
	ActiveRoute string   `json:"active_route"` // "USB", "WIFI", ""
	ActiveModel string   `json:"active_model"`
	ActiveTID   string   `json:"active_tid"`
	Devices     []Device `json:"devices"`
}

type Manager struct {
	store *config.Store

	mu           sync.RWMutex
	available    bool
	activeTID    string
	activeRoute  string
	activeModel  string
	devices      []Device
	serialCache  map[string]string
	prevUSB      string
	holdWifi     bool
	blankWifi    int
	recheckCh    chan struct{}

	capMu        sync.Mutex
	capBytes     []byte
	capAt        time.Time
}

func NewManager(store *config.Store) *Manager {
	return &Manager{
		store:       store,
		serialCache: make(map[string]string),
		recheckCh:   make(chan struct{}, 1),
	}
}

func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	devs := make([]Device, len(m.devices))
	copy(devs, m.devices)
	return Status{
		Available:   m.available,
		ActiveRoute: m.activeRoute,
		ActiveModel: m.activeModel,
		ActiveTID:   m.activeTID,
		Devices:     devs,
	}
}

func (m *Manager) TriggerRecheck() {
	select {
	case m.recheckCh <- struct{}{}:
	default:
	}
}

func (m *Manager) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		defer m.Detach()
		for {
			m.step(ctx)
			select {
			case <-ctx.Done():
				return
			case <-m.recheckCh:
			case <-ticker.C:
			}
		}
	}()
}

// LaunchNow wakes and opens the dashboard on the active (or best available) ADB device immediately.
func (m *Manager) LaunchNow(ctx context.Context) error {
	cfg := m.store.Get()
	if cfg.Mode == "off" {
		return fmt.Errorf("mode is off")
	}
	devs, err := m.listDevices(ctx)
	if err != nil {
		return err
	}
	usb, wifi := pickCandidates(devs, cfg.DeviceSerial)
	var chosen *Device
	switch cfg.Mode {
	case "usb":
		chosen = usb
	case "wifi":
		chosen = wifi
	default:
		if usb != nil {
			chosen = usb
		} else {
			chosen = wifi
		}
	}
	if chosen == nil {
		return fmt.Errorf("no ADB device found")
	}
	return m.attachAndLaunch(ctx, *chosen, cfg)
}

// Screencap captures the active (or first available) ADB phone screen as PNG,
// with a short server-side cache to avoid overloading the device.
func (m *Manager) Screencap(ctx context.Context) ([]byte, error) {
	m.capMu.Lock()
	defer m.capMu.Unlock()

	if len(m.capBytes) > 8 && time.Since(m.capAt) < 800*time.Millisecond {
		cp := make([]byte, len(m.capBytes))
		copy(cp, m.capBytes)
		return cp, nil
	}

	m.mu.RLock()
	tid := m.activeTID
	if tid == "" && len(m.devices) > 0 {
		tid = m.devices[0].TransportID
	}
	m.mu.RUnlock()

	if tid == "" {
		devs, err := m.listDevices(ctx)
		if err != nil || len(devs) == 0 {
			return nil, fmt.Errorf("no ADB device connected")
		}
		tid = devs[0].TransportID
	}

	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "adb", "-t", tid, "exec-out", "screencap", "-p").Output()
	if err != nil {
		return nil, fmt.Errorf("adb screencap: %w", err)
	}
	if len(out) < 8 || string(out[:4]) != "\x89PNG" {
		return nil, fmt.Errorf("invalid PNG screencap output (%d bytes)", len(out))
	}
	m.capBytes = out
	m.capAt = time.Now()
	cp := make([]byte, len(out))
	copy(cp, out)
	return cp, nil
}

func (m *Manager) Detach() {
	m.mu.Lock()
	tid := m.activeTID
	m.activeTID = ""
	m.activeRoute = ""
	m.activeModel = ""
	m.mu.Unlock()
	if tid != "" {
		cfg := m.store.Get()
		endpoint := fmt.Sprintf("tcp:%d", cfg.StreamPort)
		_, _ = runADB(context.Background(), "-t", tid, "reverse", "--remove", endpoint)
		log.Printf("adb: detached transport %s", tid)
	}
}

func (m *Manager) step(ctx context.Context) {
	cfg := m.store.Get()
	if cfg.Mode == "off" {
		m.Detach()
		return
	}

	devs, err := m.listDevices(ctx)
	if err != nil {
		m.mu.Lock()
		m.available = false
		m.devices = nil
		m.mu.Unlock()
		m.Detach()
		return
	}

	m.mu.Lock()
	m.available = true
	m.devices = devs
	m.mu.Unlock()

	usb, wifi := pickCandidates(devs, cfg.DeviceSerial)
	target := m.chooseTarget(cfg.Mode, usb, wifi)

	m.mu.RLock()
	curTID := m.activeTID
	m.mu.RUnlock()

	targetTID := ""
	if target != nil {
		targetTID = target.TransportID
	}
	if curTID == targetTID {
		return
	}
	m.Detach()
	if target != nil {
		if err := m.attachAndLaunch(ctx, *target, cfg); err != nil {
			log.Printf("adb: attach failed for %s: %v", target.Addr, err)
			m.Detach()
		}
	}
}

func (m *Manager) chooseTarget(mode string, usb, wifi *Device) *Device {
	m.mu.Lock()
	defer m.mu.Unlock()

	usbTID := ""
	if usb != nil {
		usbTID = usb.TransportID
	}
	if wifi == nil {
		m.blankWifi++
		if m.blankWifi >= 3 {
			m.holdWifi = false
		}
	} else {
		m.blankWifi = 0
	}

	var chosen *Device
	switch mode {
	case "usb":
		m.holdWifi = false
		chosen = usb
	case "wifi":
		m.holdWifi = false
		chosen = wifi
	default: // auto
		if usb != nil {
			m.holdWifi = false
			chosen = usb
		} else {
			if m.prevUSB != "" {
				m.holdWifi = true
			}
			if wifi != nil && !m.holdWifi {
				chosen = wifi
			}
		}
	}
	m.prevUSB = usbTID
	return chosen
}

func (m *Manager) attachAndLaunch(ctx context.Context, dev Device, cfg config.Config) error {
	endpoint := fmt.Sprintf("tcp:%d", cfg.StreamPort)
	if _, err := runADB(ctx, "-t", dev.TransportID, "reverse", endpoint, endpoint); err != nil {
		return fmt.Errorf("adb reverse: %w", err)
	}
	route := "WIFI"
	if dev.IsUSB {
		route = "USB"
	}
	_, _ = runADB(ctx, "-t", dev.TransportID, "shell", "input", "keyevent", "KEYCODE_WAKEUP")
	out, err := runADB(ctx, "-t", dev.TransportID, "shell", "am", "start",
		"-n", AndroidActivity,
		"--es", "session", cfg.Token,
		"--es", "route", route,
		"--ei", "port", fmt.Sprintf("%d", cfg.StreamPort))
	if err != nil {
		return fmt.Errorf("am start: %w (%s)", err, out)
	}
	if strings.Contains(out, "Error") {
		return fmt.Errorf("am start error: %s", out)
	}

	m.mu.Lock()
	m.activeTID = dev.TransportID
	m.activeRoute = route
	m.activeModel = dev.Model
	m.mu.Unlock()
	log.Printf("adb: started %s on %s (transport %s)", route, dev.Model, dev.TransportID)
	return nil
}

func (m *Manager) listDevices(ctx context.Context) ([]Device, error) {
	out, err := runADB(ctx, "devices", "-l")
	if err != nil {
		return nil, err
	}
	var devs []Device
	seenKeys := make(map[string]bool)
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "device" {
			continue
		}
		addr := fields[0]
		props := make(map[string]string)
		for _, f := range fields[2:] {
			if k, v, ok := strings.Cut(f, ":"); ok {
				props[k] = v
			}
		}
		tid := props["transport_id"]
		if tid == "" {
			continue
		}
		isWifi := strings.Contains(addr, ":") || strings.Contains(addr, "_adb-tls-connect")
		serial := addr
		if isWifi {
			cacheKey := addr + "|" + tid
			seenKeys[cacheKey] = true
			m.mu.RLock()
			cached := m.serialCache[cacheKey]
			m.mu.RUnlock()
			if cached == "" {
				if s, err := runADB(ctx, "-t", tid, "shell", "getprop", "ro.serialno"); err == nil && s != "" {
					cached = strings.TrimSpace(s)
					m.mu.Lock()
					m.serialCache[cacheKey] = cached
					m.mu.Unlock()
				}
			}
			if cached != "" {
				serial = cached
			}
		}
		devs = append(devs, Device{
			Addr:        addr,
			TransportID: tid,
			Serial:      serial,
			Model:       props["model"],
			IsUSB:       !isWifi,
		})
	}
	m.mu.Lock()
	for k := range m.serialCache {
		if !seenKeys[k] {
			delete(m.serialCache, k)
		}
	}
	m.mu.Unlock()
	return devs, nil
}

func pickCandidates(devs []Device, wantSerial string) (usb, wifi *Device) {
	wantSerial = strings.TrimSpace(wantSerial)
	for i := range devs {
		d := devs[i]
		if wantSerial != "" && d.Serial != wantSerial && d.Addr != wantSerial {
			continue
		}
		if d.IsUSB && usb == nil {
			cp := d
			usb = &cp
		} else if !d.IsUSB && wifi == nil {
			cp := d
			wifi = &cp
		}
	}
	return usb, wifi
}

func runADB(ctx context.Context, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "adb", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
