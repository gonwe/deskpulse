package control

import (
	"context"
	"log"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/config"
	"github.com/godbus/dbus/v5"
)

type MediaState struct {
	Player  string `json:"player"`
	Status  string `json:"status"` // "Playing", "Paused", "Stopped", ""
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Volume  int    `json:"vol"`   // 0..150, -1 if unknown
	Muted   bool   `json:"muted"`
}

type Desktop struct {
	store *config.Store
	mu    sync.RWMutex
	conn  *dbus.Conn
	state MediaState
}

func NewDesktop(store *config.Store) *Desktop {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		log.Printf("desktop: session dbus unavailable (%v); MPRIS disabled", err)
	}
	return &Desktop{
		store: store,
		conn:  conn,
		state: MediaState{Volume: -1},
	}
}

func (d *Desktop) Start(ctx context.Context) {
	go func() {
		d.poll()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				if d.conn != nil {
					_ = d.conn.Close()
				}
				return
			case <-ticker.C:
				d.poll()
			}
		}
	}()
}

func (d *Desktop) State() MediaState {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.state
}

func (d *Desktop) poll() {
	st := MediaState{Volume: -1}
	vol, muted := readMasterVolume()
	st.Volume = vol
	st.Muted = muted

	if player := d.pickActivePlayer(); player != "" {
		st.Player = shortPlayerName(player)
		obj := d.conn.Object(player, dbus.ObjectPath("/org/mpris/MediaPlayer2"))
		if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Player.PlaybackStatus"); err == nil {
			if s, ok := v.Value().(string); ok {
				st.Status = s
			}
		}
		if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Player.Metadata"); err == nil {
			if m, ok := v.Value().(map[string]dbus.Variant); ok {
				if tv, ok := m["xesam:title"]; ok {
					if s, ok := tv.Value().(string); ok {
						st.Title = strings.TrimSpace(s)
					}
				}
				if av, ok := m["xesam:artist"]; ok {
					switch x := av.Value().(type) {
					case []string:
						st.Artist = strings.Join(x, ", ")
					case string:
						st.Artist = x
					}
				}
			}
		}
	}

	d.mu.Lock()
	d.state = st
	d.mu.Unlock()
}

func (d *Desktop) pickActivePlayer() string {
	if d.conn == nil {
		return ""
	}
	var names []string
	if err := d.conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return ""
	}
	var first string
	for _, name := range names {
		if !strings.HasPrefix(name, "org.mpris.MediaPlayer2.") {
			continue
		}
		if first == "" {
			first = name
		}
		obj := d.conn.Object(name, dbus.ObjectPath("/org/mpris/MediaPlayer2"))
		if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Player.PlaybackStatus"); err == nil {
			if s, ok := v.Value().(string); ok && s == "Playing" {
				return name
			}
		}
	}
	return first
}

func shortPlayerName(busName string) string {
	s := strings.TrimPrefix(busName, "org.mpris.MediaPlayer2.")
	if idx := strings.IndexByte(s, '.'); idx > 0 {
		s = s[:idx]
	}
	return s
}

func readMasterVolume() (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Output()
	if err != nil {
		return -1, false
	}
	text := strings.TrimSpace(string(out))
	muted := strings.Contains(text, "MUTED")
	fields := strings.Fields(text)
	for _, f := range fields {
		if v, err := strconv.ParseFloat(f, 64); err == nil {
			return int(math.Round(v * 100.0)), muted
		}
	}
	return -1, muted
}

// Execute performs a desktop action triggered from the phone Deck (Page 3) or API.
func (d *Desktop) Execute(action string) {
	log.Printf("desktop: action %q", action)
	switch action {
	case "media_play_pause":
		d.mprisCall("PlayPause")
	case "media_next":
		d.mprisCall("Next")
	case "media_prev":
		d.mprisCall("Previous")
	case "vol_up":
		runAsync("wpctl", "set-volume", "-l", "1.5", "@DEFAULT_AUDIO_SINK@", "5%+")
	case "vol_down":
		runAsync("wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", "5%-")
	case "vol_mute":
		runAsync("wpctl", "set-mute", "@DEFAULT_AUDIO_SINK@", "toggle")
	case "lock_screen":
		runAsync("loginctl", "lock-session")
	case "screen_off":
		// Works across KDE Wayland, Hyprland/Sway, and X11
		runAsync("sh", "-c", "kscreen-doctor --dpms off 2>/dev/null || qdbus6 org.kde.kglobalaccel /component/org_kde_powerdevil invokeShortcut 'Turn Off Screen' 2>/dev/null || xset dpms force off 2>/dev/null || true")
	case "screenshot":
		runAsync("sh", "-c", "spectacle -b -c 2>/dev/null || grim - | wl-copy 2>/dev/null || true")
	default:
		if strings.HasPrefix(action, "macro:") {
			idx, err := strconv.Atoi(strings.TrimPrefix(action, "macro:"))
			if err == nil && idx >= 0 {
				macros := d.store.Get().Macros
				if idx < len(macros) && strings.TrimSpace(macros[idx].Command) != "" {
					runAsync("sh", "-c", macros[idx].Command)
				}
			}
		}
	}
	go func() {
		time.Sleep(180 * time.Millisecond)
		d.poll()
	}()
}

func (d *Desktop) mprisCall(method string) {
	player := d.pickActivePlayer()
	if player == "" || d.conn == nil {
		return
	}
	obj := d.conn.Object(player, dbus.ObjectPath("/org/mpris/MediaPlayer2"))
	_ = obj.Call("org.mpris.MediaPlayer2.Player."+method, 0).Err
}

func runAsync(bin string, args ...string) {
	cmd := exec.Command(bin, args...)
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}
