package server

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/adb"
	"github.com/gonwe/deskpulse/daemon/internal/audio"
	"github.com/gonwe/deskpulse/daemon/internal/camera"
	"github.com/gonwe/deskpulse/daemon/internal/config"
	"github.com/gonwe/deskpulse/daemon/internal/control"
	"github.com/gonwe/deskpulse/daemon/internal/metrics"
	"github.com/gonwe/deskpulse/daemon/internal/notify"
)

type ClientState struct {
	Connected  bool      `json:"connected"`
	Route      string    `json:"route"`
	RemoteIP   string    `json:"remote_ip"`
	Battery    int       `json:"battery"`
	Light      int       `json:"light"`
	Font       int       `json:"font"`
	Skin       int       `json:"skin"`
	Page       int       `json:"page"`
	Mic        bool      `json:"mic"`
	MicGain    float64   `json:"mic_gain"`
	MicLevelDB int       `json:"mic_level_db"`
	Speaker    bool      `json:"speaker"`
	CamActive  bool      `json:"cam_active"`
	CamFacing  string    `json:"cam_facing"`
	CamFPS     int       `json:"cam_fps"`
	LastSeen   time.Time `json:"last_seen"`
}

type NotifyFrameCfg struct {
	Enabled    bool `json:"enabled"`
	Sound      bool `json:"sound"`
	DisplaySec int  `json:"display_sec"`
}

type Frame struct {
	Version       int                      `json:"v"`
	Route         string                   `json:"route"`
	System        metrics.SystemSnapshot   `json:"sys"`
	Weather       *metrics.WeatherSnapshot `json:"wx,omitempty"`
	Quota         metrics.QuotaSnapshot    `json:"quota"`
	Media         control.MediaState       `json:"media"`
	Camera        camera.Status            `json:"cam"`
	Rotate        config.AutoRotateConfig  `json:"rotate"`
	NotifyCfg     NotifyFrameCfg           `json:"notify_cfg"`
	Notifications []notify.Item            `json:"notifications,omitempty"`
	Macros        []string                 `json:"macros,omitempty"`
	Cmd           *RemoteCmd               `json:"cmd,omitempty"`
}

type RemoteCmd struct {
	Light     *int    `json:"light,omitempty"`
	Font      *int    `json:"font,omitempty"`
	Skin      *int    `json:"skin,omitempty"`
	Page      *int    `json:"page,omitempty"`
	CamToggle *bool   `json:"cam_on,omitempty"`
	CamFacing *string `json:"cam_facing,omitempty"`
}

type PhoneReport struct {
	Battery *int   `json:"bat"`
	Light   *int   `json:"light"`
	Font    *int   `json:"font"`
	Skin    *int   `json:"skin"`
	Page    *int   `json:"page"`
	Mic     *bool  `json:"mic"`
	Speaker *bool  `json:"speaker"`
	Action  string `json:"action"`
}

type StreamServer struct {
	store   *config.Store
	sys     *metrics.SystemCollector
	wx      *metrics.WeatherCollector
	quota   *metrics.QuotaCollector
	audio   *audio.Bridge
	cam     *camera.Bridge
	desktop *control.Desktop
	notif   *notify.Watcher
	adbMgr  *adb.Manager

	mu               sync.RWMutex
	listener         net.Listener
	statusConns      map[net.Conn]chan struct{}
	clientState      ClientState
	pendingLight     *int
	pendingFont      *int
	pendingSkin      *int
	pendingPage      *int
	pendingCamOn     *bool
	pendingCamFacing *string
	lastFrame        *Frame
}

func NewStreamServer(
	store *config.Store,
	sys *metrics.SystemCollector,
	wx *metrics.WeatherCollector,
	quota *metrics.QuotaCollector,
	audioBridge *audio.Bridge,
	camBridge *camera.Bridge,
	desktop *control.Desktop,
	notif *notify.Watcher,
	adbMgr *adb.Manager,
) *StreamServer {
	return &StreamServer{
		store:       store,
		sys:         sys,
		wx:          wx,
		quota:       quota,
		audio:       audioBridge,
		cam:         camBridge,
		desktop:     desktop,
		notif:       notif,
		adbMgr:      adbMgr,
		statusConns: make(map[net.Conn]chan struct{}),
		clientState: ClientState{Battery: -1, Light: 1, CamFacing: "front"},
	}
}

// WakePush triggers an immediate frame push to all connected phone clients
// (used so KDE notifications appear on the phone in <50ms instead of waiting 1s).
func (s *StreamServer) WakePush() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ch := range s.statusConns {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *StreamServer) Start(ctx context.Context) error {
	cfg := s.store.Get()
	bindHost := "127.0.0.1"
	if cfg.AllowLAN {
		bindHost = "0.0.0.0"
	}
	addr := fmt.Sprintf("%s:%d", bindHost, cfg.StreamPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()
	log.Printf("stream: listening on %s", addr)

	go func() {
		<-ctx.Done()
		_ = ln.Close()
		s.CloseAllClients()
	}()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				select {
				case <-ctx.Done():
					return
				default:
					continue
				}
			}
			go s.handleConn(ctx, conn)
		}
	}()
	return nil
}

func (s *StreamServer) CloseAllClients() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.statusConns {
		_ = c.Close()
	}
}

func (s *StreamServer) SetLight(mode int) {
	if mode < 0 || mode > 2 {
		return
	}
	s.mu.Lock()
	v := mode
	s.pendingLight = &v
	s.clientState.Light = mode
	s.mu.Unlock()
}

func (s *StreamServer) SetFont(mode int) {
	if mode < 0 || mode > 2 {
		return
	}
	s.mu.Lock()
	v := mode
	s.pendingFont = &v
	s.clientState.Font = mode
	s.mu.Unlock()
}

func (s *StreamServer) SetSkin(mode int) {
	if mode < 0 || mode > 3 {
		return
	}
	s.mu.Lock()
	v := mode
	s.pendingSkin = &v
	s.clientState.Skin = mode
	s.mu.Unlock()
}

func (s *StreamServer) SetPage(page int) {
	if page < 0 || page > 2 {
		return
	}
	s.mu.Lock()
	v := page
	s.pendingPage = &v
	s.clientState.Page = page
	s.mu.Unlock()
}

func (s *StreamServer) SetCamera(on *bool, facing *string) {
	s.mu.Lock()
	if on != nil {
		v := *on
		s.pendingCamOn = &v
	}
	if facing != nil && (*facing == "front" || *facing == "back") {
		v := *facing
		s.pendingCamFacing = &v
	}
	s.mu.Unlock()
}

func (s *StreamServer) ApplyPreset(name string) bool {
	var skin, font, light int
	switch name {
	case "minimal":
		skin, font, light = 0, 0, 1
	case "industrial":
		skin, font, light = 1, 2, 0
	case "eva":
		skin, font, light = 2, 1, 0
	case "matrix":
		skin, font, light = 3, 2, 0
	default:
		return false
	}
	s.mu.Lock()
	s.pendingSkin = &skin
	s.pendingFont = &font
	s.pendingLight = &light
	s.clientState.Skin = skin
	s.clientState.Font = font
	s.clientState.Light = light
	s.mu.Unlock()
	return true
}

func (s *StreamServer) ClientState() ClientState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.clientState
	st.Connected = len(s.statusConns) > 0
	st.Mic = s.audio.MicActive()
	st.MicGain = s.audio.MicGain()
	st.MicLevelDB = s.audio.MicLevelDB()
	st.Speaker = s.audio.SpeakerActive()
	camSt := s.cam.Status()
	st.CamActive = camSt.Active
	st.CamFacing = camSt.Facing
	st.CamFPS = camSt.FPS
	return st
}

func (s *StreamServer) LastFrame() *Frame {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastFrame == nil {
		return nil
	}
	cp := *s.lastFrame
	return &cp
}

func (s *StreamServer) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	reader := bufio.NewReaderSize(conn, 1024)
	line, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	parts := strings.Fields(strings.TrimSpace(line))
	if len(parts) < 2 {
		return
	}
	token := parts[0]
	kind := parts[1]

	cfg := s.store.Get()
	if subtle.ConstantTimeCompare([]byte(token), []byte(cfg.Token)) != 1 {
		_, _ = conn.Write([]byte{'-'})
		return
	}
	_ = conn.SetDeadline(time.Time{})

	switch kind {
	case "status":
		s.serveStatus(ctx, conn, reader)
	case "mic", "speaker":
		if err := s.audio.Serve(ctx, conn, kind); err != nil {
			log.Printf("audio (%s): closed (%v)", kind, err)
		}
	case "camera", "cam_front", "cam_back":
		facing := "front"
		if kind == "cam_back" || (len(parts) >= 3 && parts[2] == "back") {
			facing = "back"
		}
		if err := s.cam.Serve(ctx, conn, facing, cfg.CameraDevice); err != nil {
			log.Printf("camera (%s): closed (%v)", facing, err)
		}
	default:
		_, _ = conn.Write([]byte{'-'})
	}
}

func (s *StreamServer) serveStatus(ctx context.Context, conn net.Conn, reader *bufio.Reader) {
	if _, err := conn.Write([]byte{'+'}); err != nil {
		return
	}

	remoteHost, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	isLoopback := remoteHost == "127.0.0.1" || remoteHost == "::1"

	wakeCh := make(chan struct{}, 1)
	s.mu.Lock()
	s.statusConns[conn] = wakeCh
	s.clientState.RemoteIP = remoteHost
	s.clientState.LastSeen = time.Now()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.statusConns, conn)
		if len(s.statusConns) == 0 {
			s.clientState.Connected = false
			s.clientState.Route = ""
		}
		s.mu.Unlock()
	}()

	// Read optional JSON telemetry/reports back from the phone (battery, light theme)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var rep PhoneReport
			if err := json.Unmarshal([]byte(line), &rep); err == nil {
				s.mu.Lock()
				if rep.Battery != nil {
					s.clientState.Battery = *rep.Battery
				}
				if rep.Light != nil {
					s.clientState.Light = *rep.Light
				}
				if rep.Font != nil {
					s.clientState.Font = *rep.Font
				}
				if rep.Skin != nil {
					s.clientState.Skin = *rep.Skin
				}
				if rep.Page != nil {
					s.clientState.Page = *rep.Page
				}
				s.clientState.LastSeen = time.Now()
				s.mu.Unlock()
				if rep.Action != "" {
					if rep.Action == "clear_notifications" && s.notif != nil {
						s.notif.Clear()
					} else if s.desktop != nil {
						go s.desktop.Execute(rep.Action)
					}
				}
			}
		}
	}()

	sendTick := func() error {
		cfg := s.store.Get()
		route := "LAN"
		if isLoopback {
			adbSt := s.adbMgr.Status()
			if adbSt.ActiveRoute != "" {
				route = adbSt.ActiveRoute
			} else {
				route = "USB"
			}
		}

		var cmd *RemoteCmd
		s.mu.Lock()
		s.clientState.Route = route
		s.clientState.LastSeen = time.Now()
		if s.pendingLight != nil || s.pendingFont != nil || s.pendingSkin != nil || s.pendingPage != nil || s.pendingCamOn != nil || s.pendingCamFacing != nil {
			cmd = &RemoteCmd{}
			if s.pendingLight != nil {
				v := *s.pendingLight
				cmd.Light = &v
				s.pendingLight = nil
			}
			if s.pendingFont != nil {
				v := *s.pendingFont
				cmd.Font = &v
				s.pendingFont = nil
			}
			if s.pendingSkin != nil {
				v := *s.pendingSkin
				cmd.Skin = &v
				s.pendingSkin = nil
			}
			if s.pendingPage != nil {
				v := *s.pendingPage
				cmd.Page = &v
				s.pendingPage = nil
			}
			if s.pendingCamOn != nil {
				v := *s.pendingCamOn
				cmd.CamToggle = &v
				s.pendingCamOn = nil
			}
			if s.pendingCamFacing != nil {
				v := *s.pendingCamFacing
				cmd.CamFacing = &v
				s.pendingCamFacing = nil
			}
		}
		s.mu.Unlock()

		var macroLabels []string
		for _, m := range cfg.Macros {
			macroLabels = append(macroLabels, m.Label)
		}
		var mediaSt control.MediaState
		if s.desktop != nil {
			mediaSt = s.desktop.State()
		}

		var notifs []notify.Item
		if s.notif != nil && cfg.Notify.Enabled {
			notifs = s.notif.Recent(10)
		}

		frame := Frame{
			Version: 2,
			Route:   route,
			System:  s.sys.Sample(cfg.HostLabel, cfg.NetInterface),
			Weather: s.wx.Get(),
			Quota:   s.quota.Get(),
			Media:   mediaSt,
			Camera:  s.cam.Status(),
			Rotate:  cfg.AutoRotate,
			NotifyCfg: NotifyFrameCfg{
				Enabled:    cfg.Notify.Enabled,
				Sound:      cfg.Notify.Sound,
				DisplaySec: cfg.Notify.DisplaySec,
			},
			Notifications: notifs,
			Macros:        macroLabels,
			Cmd:           cmd,
		}

		s.mu.Lock()
		s.lastFrame = &frame
		s.mu.Unlock()

		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		raw = append(raw, '\n')
		_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
		_, err = conn.Write(raw)
		return err
	}

	if err := sendTick(); err != nil {
		return
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-wakeCh:
			if err := sendTick(); err != nil {
				return
			}
		case <-ticker.C:
			if err := sendTick(); err != nil {
				return
			}
		}
	}
}
