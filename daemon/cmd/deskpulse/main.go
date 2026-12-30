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
	"github.com/gonwe/deskpulse/daemon/internal/config"
	"github.com/gonwe/deskpulse/daemon/internal/metrics"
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

	audioBridge := audio.NewBridge()
	adbMgr := adb.NewManager(store)
	streamSrv := server.NewStreamServer(store, sysCol, wxCol, quotaCol, audioBridge, adbMgr)
	if err := streamSrv.Start(ctx); err != nil {
		log.Fatalf("start stream server: %v", err)
	}

	ctrlSrv := server.NewControlServer(store, streamSrv, adbMgr, sysCol, wxCol, quotaCol, stop)
	if err := ctrlSrv.Start(ctx); err != nil {
		log.Fatalf("start control API: %v", err)
	}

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
	fmt.Printf("Mode:      %s\n", st.Mode)
	fmt.Printf("Connected: %v", st.Client.Connected)
	if st.Client.Connected {
		fmt.Printf(" (%s, battery=%d%%, theme=%s, font=%s, mic=%v, speaker=%v)",
			st.Client.Route, st.Client.Battery, themeName, fontName, st.Client.Mic, st.Client.Speaker)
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
