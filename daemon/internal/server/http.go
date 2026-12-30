package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/adb"
	"github.com/gonwe/deskpulse/daemon/internal/audio"
	"github.com/gonwe/deskpulse/daemon/internal/camera"
	"github.com/gonwe/deskpulse/daemon/internal/config"
	"github.com/gonwe/deskpulse/daemon/internal/control"
	"github.com/gonwe/deskpulse/daemon/internal/metrics"
	"github.com/gonwe/deskpulse/daemon/internal/notify"
)

//go:embed web/index.html
var settingsPageHTML []byte

type ControlServer struct {
	store   *config.Store
	stream  *StreamServer
	adbMgr  *adb.Manager
	sys     *metrics.SystemCollector
	wx      *metrics.WeatherCollector
	quota   *metrics.QuotaCollector
	audio   *audio.Bridge
	cam     *camera.Bridge
	desktop *control.Desktop
	notif   *notify.Watcher
	onQuit  func()
}

func NewControlServer(
	store *config.Store,
	stream *StreamServer,
	adbMgr *adb.Manager,
	sys *metrics.SystemCollector,
	wx *metrics.WeatherCollector,
	quota *metrics.QuotaCollector,
	audioBridge *audio.Bridge,
	cam *camera.Bridge,
	desktop *control.Desktop,
	notif *notify.Watcher,
	onQuit func(),
) *ControlServer {
	return &ControlServer{
		store:   store,
		stream:  stream,
		adbMgr:  adbMgr,
		sys:     sys,
		wx:      wx,
		quota:   quota,
		audio:   audioBridge,
		cam:     cam,
		desktop: desktop,
		notif:   notif,
		onQuit:  onQuit,
	}
}

func (c *ControlServer) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/", c.store.Get().ControlPort)
}

func (c *ControlServer) ApplyMode(mode string) (config.Config, error) {
	cfg, err := c.store.Update(func(x *config.Config) { x.Mode = mode })
	if err != nil {
		return cfg, err
	}
	if mode == "off" {
		c.adbMgr.Detach()
		c.stream.CloseAllClients()
	} else {
		c.adbMgr.TriggerRecheck()
	}
	return cfg, nil
}

func (c *ControlServer) Start(ctx context.Context) error {
	cfg := c.store.Get()
	addr := fmt.Sprintf("127.0.0.1:%d", cfg.ControlPort)

	mux := http.NewServeMux()
	mux.HandleFunc("/", c.handleIndex)
	mux.HandleFunc("/api/status", c.handleStatus)
	mux.HandleFunc("/api/mode", c.handleMode)
	mux.HandleFunc("/api/launch", c.handleLaunch)
	mux.HandleFunc("/api/light", c.handleLight)
	mux.HandleFunc("/api/font", c.handleFont)
	mux.HandleFunc("/api/skin", c.handleSkin)
	mux.HandleFunc("/api/page", c.handlePage)
	mux.HandleFunc("/api/preset", c.handlePreset)
	mux.HandleFunc("/api/camera", c.handleCamera)
	mux.HandleFunc("/api/cam.mjpg", c.handleCamMJPEG)
	mux.HandleFunc("/api/cam.jpg", c.handleCamJPEG)
	mux.HandleFunc("/api/action", c.handleAction)
	mux.HandleFunc("/api/notify/test", c.handleNotifyTest)
	mux.HandleFunc("/api/notify/clear", c.handleNotifyClear)
	mux.HandleFunc("/api/preview.png", c.handlePreview)
	mux.HandleFunc("/api/config", c.handleConfig)
	mux.HandleFunc("/api/geocode", c.handleGeocode)
	mux.HandleFunc("/api/token/rotate", c.handleTokenRotate)
	mux.HandleFunc("/api/quit", c.handleQuit)

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("control: HTTP API listening on http://%s", addr)

	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("control: server error: %v", err)
		}
	}()
	return nil
}

func (c *ControlServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg := c.store.Get()
	frame := c.stream.LastFrame()
	var sysSnap metrics.SystemSnapshot
	if frame != nil {
		sysSnap = frame.System
	} else {
		sysSnap = c.sys.Sample(cfg.HostLabel, cfg.NetInterface)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"mode":       cfg.Mode,
		"streamPort": cfg.StreamPort,
		"allowLan":   cfg.AllowLAN,
		"token":      cfg.Token,
		"lanIps":     localLANIPs(),
		"client":     c.stream.ClientState(),
		"adb":        c.adbMgr.Status(),
		"sys":        sysSnap,
		"wx":         c.wx.Get(),
		"quota":         c.quota.Get(),
		"media":         c.desktop.State(),
		"camera":        c.cam.Status(),
		"weatherCfg":    cfg.Weather,
		"autoRotate":    cfg.AutoRotate,
		"nightSchedule": cfg.NightSchedule,
		"notify":        cfg.Notify,
		"notifyReady":   c.notif != nil && c.notif.Connected(),
		"notifications": c.recentNotifications(),
	})
}

func (c *ControlServer) recentNotifications() []notify.Item {
	if c.notif == nil {
		return nil
	}
	return c.notif.Recent(10)
}

func (c *ControlServer) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		App     string `json:"app"`
		Summary string `json:"summary"`
		Body    string `json:"body"`
		Urgency int    `json:"urgency"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.App == "" {
		body.App = "KDE 桌面"
	}
	if body.Summary == "" {
		body.Summary = "通知同步测试成功"
	}
	if body.Body == "" {
		body.Body = "来自电脑 KDE 桌面的实时提醒，已同步显示到手机仪表盘。"
	}
	if body.Urgency == 0 {
		body.Urgency = 1
	}
	if c.notif == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "notifier unavailable"})
		return
	}
	it := c.notif.Push(body.App, body.Summary, body.Body, body.Urgency)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": it})
}

func (c *ControlServer) handleNotifyClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	if c.notif != nil {
		c.notif.Clear()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (c *ControlServer) handleMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	switch body.Mode {
	case "auto", "usb", "wifi", "off":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid mode"})
		return
	}
	cfg, err := c.ApplyMode(body.Mode)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": cfg.Mode})
}

func (c *ControlServer) handleLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	if err := c.adbMgr.LaunchNow(r.Context()); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (c *ControlServer) handleLight(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Light int `json:"light"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if body.Light < 0 || body.Light > 2 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "light must be 0, 1, or 2"})
		return
	}
	c.stream.SetLight(body.Light)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "light": body.Light})
}

func (c *ControlServer) handleFont(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Font int `json:"font"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if body.Font < 0 || body.Font > 2 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "font must be 0, 1, or 2"})
		return
	}
	c.stream.SetFont(body.Font)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "font": body.Font})
}

func (c *ControlServer) handleSkin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Skin int `json:"skin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if body.Skin < 0 || body.Skin > 3 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "skin must be 0..3"})
		return
	}
	c.stream.SetSkin(body.Skin)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "skin": body.Skin})
}

func (c *ControlServer) handlePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Page int `json:"page"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if body.Page < 0 || body.Page > 2 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "page must be 0, 1, or 2"})
		return
	}
	c.stream.SetPage(body.Page)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "page": body.Page})
}

func (c *ControlServer) handlePreset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Preset string `json:"preset"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !c.stream.ApplyPreset(body.Preset) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown preset"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "preset": body.Preset})
}

func (c *ControlServer) handleCamera(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		On     *bool   `json:"on"`
		Facing *string `json:"facing"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	c.stream.SetCamera(body.On, body.Facing)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (c *ControlServer) handleCamMJPEG(w http.ResponseWriter, r *http.Request) {
	c.cam.ServeHTTPMJPEG(w, r)
}

func (c *ControlServer) handleCamJPEG(w http.ResponseWriter, r *http.Request) {
	jpg, ok := c.cam.LatestJPEG()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "camera inactive"})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jpg)
}

func (c *ControlServer) handleAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	c.desktop.Execute(body.Action)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (c *ControlServer) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET required"})
		return
	}
	png, err := c.adbMgr.Screencap(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}

func (c *ControlServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, c.store.Get())
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET or POST required"})
		return
	}
	var patch struct {
		HostLabel    *string               `json:"host_label"`
		DeviceSerial *string               `json:"device_serial"`
		NetInterface *string               `json:"net_interface"`
		PingHost     *string               `json:"ping_host"`
		AllowLAN     *bool                 `json:"allow_lan"`
		Weather       *config.WeatherConfig       `json:"weather"`
		Quota         *config.QuotaConfig         `json:"quota"`
		AutoRotate    *config.AutoRotateConfig    `json:"auto_rotate"`
		NightSchedule *config.NightScheduleConfig `json:"night_schedule"`
		Notify        *config.NotifyConfig        `json:"notify"`
		CameraDevice  *string                     `json:"camera_device"`
		MicGain       *float64                    `json:"mic_gain"`
		Macros        *[]config.MacroButton       `json:"macros"`
	}
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	cfg, err := c.store.Update(func(x *config.Config) {
		if patch.HostLabel != nil {
			x.HostLabel = *patch.HostLabel
		}
		if patch.DeviceSerial != nil {
			x.DeviceSerial = *patch.DeviceSerial
		}
		if patch.NetInterface != nil {
			x.NetInterface = *patch.NetInterface
		}
		if patch.PingHost != nil {
			x.PingHost = *patch.PingHost
		}
		if patch.AllowLAN != nil {
			x.AllowLAN = *patch.AllowLAN
		}
		if patch.Weather != nil {
			x.Weather = *patch.Weather
		}
		if patch.Quota != nil {
			x.Quota = *patch.Quota
		}
		if patch.AutoRotate != nil {
			x.AutoRotate = *patch.AutoRotate
		}
		if patch.NightSchedule != nil {
			x.NightSchedule = *patch.NightSchedule
		}
		if patch.Notify != nil {
			x.Notify = *patch.Notify
		}
		if patch.CameraDevice != nil {
			x.CameraDevice = *patch.CameraDevice
		}
		if patch.MicGain != nil {
			x.MicGain = *patch.MicGain
		}
		if patch.Macros != nil {
			x.Macros = *patch.Macros
		}
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if patch.MicGain != nil && c.audio != nil {
		c.audio.SetMicGain(cfg.MicGain)
	}
	if patch.Weather != nil {
		c.wx.TriggerRefresh()
	}
	if patch.Quota != nil {
		c.quota.TriggerRefresh()
	}
	if patch.DeviceSerial != nil {
		c.adbMgr.TriggerRecheck()
	}
	if patch.Notify != nil {
		c.stream.WakePush()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": cfg})
}

func (c *ControlServer) handleGeocode(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing q"})
		return
	}
	res, err := metrics.SearchCity(r.Context(), q)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "results": res})
}

func (c *ControlServer) handleTokenRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	cfg, err := c.store.Update(func(x *config.Config) {
		x.Token = config.GenerateToken()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	c.stream.CloseAllClients()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "token": cfg.Token})
}

func (c *ControlServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(settingsPageHTML)
}

func (c *ControlServer) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	if c.onQuit != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			c.onQuit()
		}()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func isVirtualLANIface(name string) bool {
	for _, p := range []string{"lo", "docker", "br-", "veth", "virbr", "tailscale", "tun", "tap", "wg", "Meta", "mihomo", "clash", "zt"} {
		if name == p || strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func localLANIPs() []string {
	var ips []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isVirtualLANIface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			if ip4.IsPrivate() {
				ips = append(ips, ip4.String())
			}
		}
	}
	return ips
}
