package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const (
	DefaultStreamPort  = 15954
	DefaultControlPort = 15955
)

type WeatherConfig struct {
	Enabled bool    `json:"enabled"`
	City    string  `json:"city"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

type QuotaConfig struct {
	Enabled       bool   `json:"enabled"`
	Primary       string `json:"primary"`        // "codex", "antigravity", "command", or ""
	Secondary     string `json:"secondary"`      // "antigravity", "codex", "command", or ""
	Command       string `json:"command"`        // optional custom command returning JSON
	RefreshSec    int    `json:"refresh_sec"`    // default 60
	CodexPath     string `json:"codex_path"`     // optional override
	AntigravityPath string `json:"antigravity_path"` // optional override
}

type AutoRotateConfig struct {
	Enabled     bool `json:"enabled"`
	IntervalMin int  `json:"interval_min"` // minutes on Page 1 before switching to Page 2 (default 30)
	StaySec     int  `json:"stay_sec"`     // seconds to stay on Page 2 before returning to Page 1 (default 60)
}

type NightScheduleConfig struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`     // "HH:MM", e.g. "22:00"
	End      string `json:"end"`       // "HH:MM", e.g. "07:30"
	DayLight int    `json:"day_light"` // 0=标准, 1=护眼
}

type NotifyConfig struct {
	Enabled    bool     `json:"enabled"`     // Forward KDE / desktop notifications to phone
	Sound      bool     `json:"sound"`       // Gentle chime + haptic alert on phone
	DisplaySec int      `json:"display_sec"` // Heads-up banner display duration in seconds (3..30)
	MinUrgency int      `json:"min_urgency"` // 0=all, 1=normal+, 2=critical only
	RespectDND bool     `json:"respect_dnd"` // Pause forwarding when KDE Do Not Disturb is active
	IgnoreApps []string `json:"ignore_apps"` // App names/substrings to ignore
}

type MacroButton struct {
	Label   string `json:"label"`
	Command string `json:"command"`
}

type Config struct {
	Mode          string              `json:"mode"`           // "auto", "usb", "wifi", "off"
	DeviceSerial  string              `json:"device_serial"`  // empty = auto-detect first ADB device
	StreamPort    int                 `json:"stream_port"`    // TCP data/audio/camera port (default 15954)
	ControlPort   int                 `json:"control_port"`   // Local HTTP API port for CLI/Plasmoid (default 15955)
	AllowLAN      bool                `json:"allow_lan"`      // Bind stream port on 0.0.0.0 for direct Wi-Fi
	Token         string              `json:"token"`          // Shared 32-hex auth token
	HostLabel     string              `json:"host_label"`     // Optional display label (empty = hostname)
	NetInterface  string              `json:"net_interface"`  // Empty = auto-detect active non-loopback NIC
	PingHost      string              `json:"ping_host"`      // Empty = disable ping (default "223.5.5.5")
	CameraDevice  string              `json:"camera_device"`  // Optional /dev/videoX override for v4l2loopback
	MicGain       float64             `json:"mic_gain"`       // Software mic gain multiplier (0.5..6.0, default 2.5)
	Weather       WeatherConfig       `json:"weather"`
	Quota         QuotaConfig         `json:"quota"`
	AutoRotate    AutoRotateConfig    `json:"auto_rotate"`
	NightSchedule NightScheduleConfig `json:"night_schedule"`
	Notify        NotifyConfig        `json:"notify"`
	Macros        []MacroButton       `json:"macros,omitempty"`
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func ConfigDir() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "deskpulse"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "deskpulse"), nil
}

func CacheDir() (string, error) {
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
		return filepath.Join(xdg, "deskpulse"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "deskpulse"), nil
}

func DefaultPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func GenerateToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func Default() Config {
	return Config{
		Mode:        "auto",
		StreamPort:  DefaultStreamPort,
		ControlPort: DefaultControlPort,
		AllowLAN:    true,
		Token:       GenerateToken(),
		PingHost:    "223.5.5.5",
		MicGain:     2.5,
		Weather: WeatherConfig{
			Enabled: true,
			City:    "北京",
			Lat:     39.9042,
			Lon:     116.4074,
		},
		Quota: QuotaConfig{
			Enabled:    true,
			Primary:    "codex",
			Secondary:  "antigravity",
			RefreshSec: 60,
		},
		AutoRotate: AutoRotateConfig{
			Enabled:     true,
			IntervalMin: 30,
			StaySec:     60,
		},
		NightSchedule: NightScheduleConfig{
			Enabled:  false,
			Start:    "22:00",
			End:      "07:30",
			DayLight: 1,
		},
		Notify: NotifyConfig{
			Enabled:    true,
			Sound:      true,
			DisplaySec: 8,
			MinUrgency: 0,
			RespectDND: true,
		},
	}
}

func (c *Config) normalize() {
	switch c.Mode {
	case "auto", "usb", "wifi", "off":
	default:
		c.Mode = "auto"
	}
	if c.StreamPort <= 0 || c.StreamPort > 65535 {
		c.StreamPort = DefaultStreamPort
	}
	if c.ControlPort <= 0 || c.ControlPort > 65535 {
		c.ControlPort = DefaultControlPort
	}
	if len(c.Token) < 16 {
		c.Token = GenerateToken()
	}
	if c.Quota.RefreshSec < 15 {
		c.Quota.RefreshSec = 60
	}
	if c.AutoRotate.IntervalMin < 1 {
		c.AutoRotate.IntervalMin = 30
	}
	if c.AutoRotate.StaySec < 5 {
		c.AutoRotate.StaySec = 60
	}
	if c.NightSchedule.Start == "" {
		c.NightSchedule.Start = "22:00"
	}
	if c.NightSchedule.End == "" {
		c.NightSchedule.End = "07:30"
	}
	if c.NightSchedule.DayLight < 0 || c.NightSchedule.DayLight > 1 {
		c.NightSchedule.DayLight = 1
	}
	if c.MicGain < 0.5 || c.MicGain > 6.0 {
		c.MicGain = 2.5
	}
	if c.Notify.DisplaySec < 3 || c.Notify.DisplaySec > 30 {
		c.Notify.DisplaySec = 8
	}
	if c.Notify.MinUrgency < 0 || c.Notify.MinUrgency > 2 {
		c.Notify.MinUrgency = 0
	}
}

func Load(path string) (*Store, error) {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, err
		}
	}
	cfg := Default()
	needSave := false

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			needSave = true
		} else {
			return nil, err
		}
	} else {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, err
		}
	}
	prevToken := cfg.Token
	cfg.normalize()
	if cfg.Token != prevToken {
		needSave = true
	}

	s := &Store{path: path, cfg: cfg}
	if needSave {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) Update(fn func(*Config)) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	s.cfg.normalize()
	if err := s.saveLocked(); err != nil {
		return s.cfg, err
	}
	return s.cfg, nil
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
