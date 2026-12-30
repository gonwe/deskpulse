package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/adb"
	"github.com/gonwe/deskpulse/daemon/internal/audio"
	"github.com/gonwe/deskpulse/daemon/internal/camera"
	"github.com/gonwe/deskpulse/daemon/internal/config"
	"github.com/gonwe/deskpulse/daemon/internal/control"
	"github.com/gonwe/deskpulse/daemon/internal/metrics"
	"github.com/gonwe/deskpulse/daemon/internal/notify"
	"github.com/gonwe/deskpulse/daemon/internal/server"
	"github.com/gonwe/deskpulse/daemon/internal/tray"
)

const version = "0.1.0"

func main() {
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	log.SetPrefix("[deskpulse] ")

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "serve":
		runServe(os.Args[2:])
	case "status":
		runStatus(os.Args[2:])
	case "mode":
		runMode(os.Args[2:])
	case "launch":
		runLaunch()
	case "light":
		runLight(os.Args[2:])
	case "font":
		runFont(os.Args[2:])
	case "skin":
		runSkin(os.Args[2:])
	case "page":
		runPage(os.Args[2:])
	case "preset":
		runPreset(os.Args[2:])
	case "camera", "cam":
		runCamera(os.Args[2:])
	case "mic-gain":
		runMicGain(os.Args[2:])
	case "notify-test":
		runNotifyTest(os.Args[2:])
	case "rotate":
		runRotate(os.Args[2:])
	case "token":
		runToken(os.Args[2:])
	case "city":
		runCity(os.Args[2:])
	case "settings", "ui":
		runSettings()
	case "quit", "stop":
		runQuit()
	case "version", "-v", "--version":
		fmt.Println("deskpulse", version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown subcommand: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println(`DeskPulse - Standalone Android desktop telemetry & audio peripheral daemon

Usage:
  deskpulse serve [--config PATH] [--no-tray]  Run the background daemon (with system tray)
  deskpulse status [--json]                    Show live status, LAN IPs and pairing token
  deskpulse settings                           Open the desktop settings & status popup
  deskpulse mode <auto|usb|wifi|off>           Switch connection mode
  deskpulse launch                             Wake phone and launch DeskPulse app via ADB
  deskpulse light <0|1|2>                      Switch display mode (0=标准, 1=护眼, 2=夜间)
  deskpulse font <0|1|2>                       Switch font style (0=默认, 1=EVA, 2=工控)
  deskpulse skin <0|1|2|3>                     Switch panel skin (0=极简, 1=工控, 2=EVA, 3=矩阵)
  deskpulse page <0|1|2>                       Switch phone page (0=概览, 1=深度监控, 2=桌面中控)
  deskpulse preset <minimal|industrial|eva|matrix>  Apply one-click skin+font+theme preset
  deskpulse camera <on|off|front|back>         Control phone camera stream / virtual webcam
  deskpulse mic-gain <0.5..6.0>                Set software microphone gain boost (default 2.5)
  deskpulse notify-test [title] [body]         Send a test desktop notification to the phone
  deskpulse rotate <off | min sec>             Configure auto page rotation (e.g. rotate 30 60)
  deskpulse token [show|rotate]                Show or rotate pairing token
  deskpulse city <name>                        Search city and update weather coordinates
  deskpulse quit                               Gracefully stop the running daemon
  deskpulse version                            Print version`)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json")
	noTray := fs.Bool("no-tray", false, "Disable Linux StatusNotifierItem system tray icon")
	_ = fs.Parse(args)

	store, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	log.Printf("loaded config from %s", store.Path())

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sysCol := metrics.NewSystemCollector()
	sysCol.Start(ctx, func() string { return store.Get().PingHost })

	wxCol := metrics.NewWeatherCollector()
	wxCol.Start(ctx, func() config.WeatherConfig { return store.Get().Weather })

	quotaCol := metrics.NewQuotaCollector()
	quotaCol.Start(ctx, func() config.QuotaConfig { return store.Get().Quota })

	audioBridge := audio.NewBridge(store.Get().MicGain)
	camBridge := camera.NewBridge()
	desktop := control.NewDesktop(store)
	desktop.Start(ctx)

	adbMgr := adb.NewManager(store)
	var streamSrv *server.StreamServer
	notifWatcher := notify.NewWatcher(
		func() config.NotifyConfig { return store.Get().Notify },
		func(_ notify.Item) {
			if streamSrv != nil {
				streamSrv.WakePush()
			}
		},
	)
	notifWatcher.Start(ctx)

	streamSrv = server.NewStreamServer(store, sysCol, wxCol, quotaCol, audioBridge, camBridge, desktop, notifWatcher, adbMgr)
	if err := streamSrv.Start(ctx); err != nil {
		log.Fatalf("start stream server: %v", err)
	}

	ctrlSrv := server.NewControlServer(store, streamSrv, adbMgr, sysCol, wxCol, quotaCol, audioBridge, camBridge, desktop, notifWatcher, stop)
	if err := ctrlSrv.Start(ctx); err != nil {
		log.Fatalf("start control API: %v", err)
	}

	// Scheduled automatic night mode checker (runs every 30s)
	go runNightScheduler(ctx, store, streamSrv)

	adbMgr.Start(ctx)

	if !*noTray {
		if _, err := tray.Start(ctx, tray.Callbacks{
			GetStatus: func() tray.StatusInfo {
				cfg := store.Get()
				cl := streamSrv.ClientState()
				adbSt := adbMgr.Status()
				route := cl.Route
				if route == "" {
					route = adbSt.ActiveRoute
				}
				return tray.StatusInfo{
					Connected: cl.Connected,
					Mode:      cfg.Mode,
					Route:     route,
					Model:     adbSt.ActiveModel,
					Battery:   cl.Battery,
					Light:     cl.Light,
					Font:      cl.Font,
					Skin:      cl.Skin,
					Mic:       cl.Mic,
					Speaker:   cl.Speaker,
				}
			},
			Launch: func() {
				if err := adbMgr.LaunchNow(ctx); err != nil {
					log.Printf("tray launch failed: %v", err)
				}
			},
			SetMode: func(mode string) {
				if _, err := ctrlSrv.ApplyMode(mode); err != nil {
					log.Printf("tray mode change failed: %v", err)
				}
			},
			SetLight: func(light int) {
				streamSrv.SetLight(light)
			},
			SetFont: func(font int) {
				streamSrv.SetFont(font)
			},
			SetSkin: func(skin int) {
				streamSrv.SetSkin(skin)
			},
			OpenSettings: func() {
				server.OpenSettingsWindow(ctrlSrv.URL())
			},
			Quit: func() {
				log.Printf("quit requested from tray")
				stop()
			},
		}); err != nil {
			log.Printf("tray unavailable (%v); continuing headless", err)
		}
	}

	<-ctx.Done()
	log.Printf("shutting down...")
	adbMgr.Detach()
}

func controlBase() string {
	store, err := config.Load("")
	port := config.DefaultControlPort
	if err == nil {
		port = store.Get().ControlPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func apiRequest(method, path string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, controlBase()+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return raw, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "Print raw JSON")
	_ = fs.Parse(args)

	raw, err := apiRequest(http.MethodGet, "/api/status", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Daemon unreachable: %v\n", err)
		os.Exit(1)
	}
	if *asJSON {
		fmt.Println(string(raw))
		return
	}
	var st struct {
		Mode       string   `json:"mode"`
		StreamPort int      `json:"streamPort"`
		AllowLAN   bool     `json:"allowLan"`
		Token      string   `json:"token"`
		LanIPs     []string `json:"lanIps"`
		Client     struct {
			Connected bool   `json:"connected"`
			Route     string `json:"route"`
			Battery   int    `json:"battery"`
			Light     int    `json:"light"`
			Font      int    `json:"font"`
			Skin      int    `json:"skin"`
			Page      int    `json:"page"`
			Mic       bool   `json:"mic"`
			Speaker   bool   `json:"speaker"`
		} `json:"client"`
		ADB struct {
			Available   bool   `json:"available"`
			ActiveRoute string `json:"active_route"`
			ActiveModel string `json:"active_model"`
		} `json:"adb"`
	}
	_ = json.Unmarshal(raw, &st)
	themes := []string{"标准", "护眼", "夜间"}
	themeName := "护眼"
	if st.Client.Light >= 0 && st.Client.Light < len(themes) {
		themeName = themes[st.Client.Light]
	}
	fonts := []string{"默认", "EVA", "工控"}
	fontName := "默认"
	if st.Client.Font >= 0 && st.Client.Font < len(fonts) {
		fontName = fonts[st.Client.Font]
	}
	skins := []string{"极简", "工控", "EVA", "矩阵"}
	skinName := "极简"
	if st.Client.Skin >= 0 && st.Client.Skin < len(skins) {
		skinName = skins[st.Client.Skin]
	}
	fmt.Printf("Mode:      %s\n", st.Mode)
	fmt.Printf("Connected: %v", st.Client.Connected)
	if st.Client.Connected {
		fmt.Printf(" (%s, battery=%d%%, theme=%s, font=%s, skin=%s, page=%d, mic=%v, speaker=%v)",
			st.Client.Route, st.Client.Battery, themeName, fontName, skinName, st.Client.Page+1, st.Client.Mic, st.Client.Speaker)
	}
	fmt.Println()
	if st.ADB.ActiveModel != "" {
		fmt.Printf("ADB:       %s (%s)\n", st.ADB.ActiveModel, st.ADB.ActiveRoute)
	}
	fmt.Printf("Stream:    port %d (LAN=%v, IPs=%s)\n", st.StreamPort, st.AllowLAN, strings.Join(st.LanIPs, ", "))
	fmt.Printf("Token:     %s\n", st.Token)
}

func runMode(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse mode <auto|usb|wifi|off>")
		os.Exit(2)
	}
	mode := args[0]
	if _, err := apiRequest(http.MethodPost, "/api/mode", map[string]string{"mode": mode}); err != nil {
		// Fall back to direct config edit if daemon is stopped
		store, lerr := config.Load("")
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
			os.Exit(1)
		}
		if _, uerr := store.Update(func(c *config.Config) { c.Mode = mode }); uerr != nil {
			fmt.Fprintf(os.Stderr, "Failed: %v\n", uerr)
			os.Exit(1)
		}
		fmt.Printf("Saved mode=%s (daemon offline)\n", mode)
		return
	}
	fmt.Printf("Mode set to %s\n", mode)
}

func runLaunch() {
	if _, err := apiRequest(http.MethodPost, "/api/launch", nil); err != nil {
		fmt.Fprintf(os.Stderr, "Launch failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Dashboard launched on phone")
}

func runLight(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse light <0|1|2>")
		os.Exit(2)
	}
	v, err := strconv.Atoi(args[0])
	if err != nil || v < 0 || v > 2 {
		fmt.Fprintln(os.Stderr, "Light must be 0 (标准), 1 (护眼), or 2 (夜间)")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/light", map[string]int{"light": v}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Display theme set to %d\n", v)
}

func runFont(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse font <0|1|2>")
		os.Exit(2)
	}
	v, err := strconv.Atoi(args[0])
	if err != nil || v < 0 || v > 2 {
		fmt.Fprintln(os.Stderr, "Font must be 0 (默认), 1 (EVA), or 2 (工控)")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/font", map[string]int{"font": v}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Font style set to %d\n", v)
}

func runSkin(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse skin <0|1|2|3>")
		os.Exit(2)
	}
	v, err := strconv.Atoi(args[0])
	if err != nil || v < 0 || v > 3 {
		fmt.Fprintln(os.Stderr, "Skin must be 0 (极简), 1 (工控), 2 (EVA), or 3 (矩阵)")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/skin", map[string]int{"skin": v}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Panel skin set to %d\n", v)
}

func runPage(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse page <0|1|2>")
		os.Exit(2)
	}
	v, err := strconv.Atoi(args[0])
	if err != nil || v < 0 || v > 2 {
		fmt.Fprintln(os.Stderr, "Page must be 0, 1, or 2")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/page", map[string]int{"page": v}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Page set to %d\n", v+1)
}

func runPreset(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse preset <minimal|industrial|eva|matrix>")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/preset", map[string]string{"preset": args[0]}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Applied preset: %s\n", args[0])
}

func runCamera(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse camera <on|off|front|back>")
		os.Exit(2)
	}
	payload := map[string]any{}
	switch args[0] {
	case "on":
		payload["on"] = true
	case "off":
		payload["on"] = false
	case "front", "back":
		payload["facing"] = args[0]
		payload["on"] = true
	default:
		fmt.Fprintln(os.Stderr, "Usage: deskpulse camera <on|off|front|back>")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/camera", payload); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Camera command sent: %s\n", args[0])
}

func runMicGain(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse mic-gain <0.5..6.0>")
		os.Exit(2)
	}
	v, err := strconv.ParseFloat(args[0], 64)
	if err != nil || v < 0.5 || v > 6.0 {
		fmt.Fprintln(os.Stderr, "Mic gain must be between 0.5 and 6.0 (default 2.5)")
		os.Exit(2)
	}
	if _, err := apiRequest(http.MethodPost, "/api/config", map[string]any{"mic_gain": v}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Mic gain set to %.1fx\n", v)
}

func runNotifyTest(args []string) {
	payload := map[string]any{
		"app":     "KDE 桌面",
		"summary": "通知同步测试成功",
		"body":    "这是一条来自桌面的实时提醒，已同步推送至手机仪表盘。",
		"urgency": 1,
	}
	if len(args) >= 1 {
		payload["summary"] = args[0]
	}
	if len(args) >= 2 {
		payload["body"] = strings.Join(args[1:], " ")
	}
	if _, err := apiRequest(http.MethodPost, "/api/notify/test", payload); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Test notification pushed to phone")
}

func runNightScheduler(ctx context.Context, store *config.Store, streamSrv *server.StreamServer) {
	lastNight := -1
	check := func() {
		cfg := store.Get().NightSchedule
		if !cfg.Enabled {
			lastNight = -1
			return
		}
		isNight := inTimeRange(time.Now(), cfg.Start, cfg.End)
		val := 0
		if isNight {
			val = 1
		}
		if val == lastNight {
			return
		}
		lastNight = val
		if isNight {
			streamSrv.SetLight(2)
		} else {
			streamSrv.SetLight(cfg.DayLight)
		}
	}
	check()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func inTimeRange(now time.Time, startStr, endStr string) bool {
	parseHHMM := func(s string) (int, bool) {
		hStr, mStr, ok := strings.Cut(strings.TrimSpace(s), ":")
		if !ok {
			return 0, false
		}
		h, err1 := strconv.Atoi(hStr)
		m, err2 := strconv.Atoi(mStr)
		if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			return 0, false
		}
		return h*60 + m, true
	}
	s, ok1 := parseHHMM(startStr)
	e, ok2 := parseHHMM(endStr)
	if !ok1 || !ok2 {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if s <= e {
		return cur >= s && cur < e
	}
	return cur >= s || cur < e
}

func runRotate(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse rotate <off | interval_min stay_sec>")
		os.Exit(2)
	}
	var rot config.AutoRotateConfig
	if args[0] == "off" {
		rot = config.AutoRotateConfig{Enabled: false, IntervalMin: 30, StaySec: 60}
	} else {
		iv, err1 := strconv.Atoi(args[0])
		st := 60
		var err2 error
		if len(args) >= 2 {
			st, err2 = strconv.Atoi(args[1])
		}
		if err1 != nil || err2 != nil || iv < 1 || st < 5 {
			fmt.Fprintln(os.Stderr, "Usage: deskpulse rotate <off | interval_min(>=1) stay_sec(>=5)>")
			os.Exit(2)
		}
		rot = config.AutoRotateConfig{Enabled: true, IntervalMin: iv, StaySec: st}
	}
	if _, err := apiRequest(http.MethodPost, "/api/config", map[string]any{"auto_rotate": rot}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
	if rot.Enabled {
		fmt.Printf("Auto-rotate enabled: every %d min -> Page 2 for %d sec\n", rot.IntervalMin, rot.StaySec)
	} else {
		fmt.Println("Auto-rotate disabled")
	}
}

func runToken(args []string) {
	action := "show"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "show":
		store, err := config.Load("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(store.Get().Token)
	case "rotate":
		raw, err := apiRequest(http.MethodPost, "/api/token/rotate", nil)
		if err != nil {
			store, lerr := config.Load("")
			if lerr != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			cfg, _ := store.Update(func(c *config.Config) { c.Token = config.GenerateToken() })
			fmt.Println(cfg.Token)
			return
		}
		var out struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(raw, &out)
		fmt.Println(out.Token)
	default:
		fmt.Fprintln(os.Stderr, "Usage: deskpulse token [show|rotate]")
		os.Exit(2)
	}
}

func runCity(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: deskpulse city <city-name>")
		os.Exit(2)
	}
	name := strings.Join(args, " ")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	results, err := metrics.SearchCity(ctx, name)
	if err != nil || len(results) == 0 {
		fmt.Fprintf(os.Stderr, "City not found: %s (%v)\n", name, err)
		os.Exit(1)
	}
	top := results[0]
	wx := config.WeatherConfig{
		Enabled: true,
		City:    top.Name,
		Lat:     top.Lat,
		Lon:     top.Lon,
	}
	if _, err := apiRequest(http.MethodPost, "/api/config", map[string]any{"weather": wx}); err != nil {
		store, lerr := config.Load("")
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		_, _ = store.Update(func(c *config.Config) { c.Weather = wx })
	}
	fmt.Printf("Weather city set to %s (%s, %.4f, %.4f)\n", top.Name, top.Country, top.Lat, top.Lon)
}

func runSettings() {
	if _, err := apiRequest(http.MethodGet, "/api/status", nil); err != nil {
		// Try starting systemd user service automatically if installed
		_ = exec.Command("systemctl", "--user", "start", "deskpulse.service").Run()
		time.Sleep(800 * time.Millisecond)
	}
	server.OpenSettingsWindow(controlBase() + "/")
}

func runQuit() {
	if _, err := apiRequest(http.MethodPost, "/api/quit", nil); err != nil {
		fmt.Fprintf(os.Stderr, "Daemon not running or unreachable: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("DeskPulse daemon stopped")
}
