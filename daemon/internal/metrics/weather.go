package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/config"
)

type WeatherSnapshot struct {
	City     string `json:"city"`
	Code     int    `json:"code"`
	Temp     int    `json:"temp"`
	Feels    int    `json:"feels"`
	High     int    `json:"high"`
	Low      int    `json:"low"`
	AQI      int    `json:"aqi"`
	PM25     int    `json:"pm25"`
	PM10     int    `json:"pm10"`
	Ozone    int    `json:"o3"`
	Updated  int64  `json:"updated"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

type WeatherCollector struct {
	mu        sync.RWMutex
	snapshot  *WeatherSnapshot
	cachePath string
	client    *http.Client
	notifyCh  chan struct{}
}

func NewWeatherCollector() *WeatherCollector {
	cacheDir, _ := config.CacheDir()
	cachePath := ""
	if cacheDir != "" {
		cachePath = filepath.Join(cacheDir, "weather.json")
	}
	w := &WeatherCollector{
		cachePath: cachePath,
		client:    &http.Client{Timeout: 10 * time.Second},
		notifyCh:  make(chan struct{}, 1),
	}
	w.loadCache()
	return w
}

func (w *WeatherCollector) TriggerRefresh() {
	select {
	case w.notifyCh <- struct{}{}:
	default:
	}
}

func (w *WeatherCollector) Get() *WeatherSnapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.snapshot == nil {
		return nil
	}
	cp := *w.snapshot
	return &cp
}

func (w *WeatherCollector) Start(ctx context.Context, cfgFn func() config.WeatherConfig) {
	go func() {
		for {
			cfg := cfgFn()
			wait := 15 * time.Minute
			if !cfg.Enabled {
				w.mu.Lock()
				w.snapshot = nil
				w.mu.Unlock()
				wait = 5 * time.Minute
			} else if w.needsRefresh(cfg) {
				if snap, err := w.fetch(ctx, cfg); err == nil {
					w.mu.Lock()
					w.snapshot = snap
					w.mu.Unlock()
					w.saveCache(snap)
				} else {
					wait = 90 * time.Second
				}
			}

			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-w.notifyCh:
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
}

func (w *WeatherCollector) needsRefresh(cfg config.WeatherConfig) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.snapshot == nil {
		return true
	}
	if w.snapshot.City != cfg.City || math.Abs(w.snapshot.Lat-cfg.Lat) > 0.01 || math.Abs(w.snapshot.Lon-cfg.Lon) > 0.01 {
		return true
	}
	return time.Since(time.Unix(w.snapshot.Updated, 0)) > 15*time.Minute
}

func (w *WeatherCollector) fetch(ctx context.Context, cfg config.WeatherConfig) (*WeatherSnapshot, error) {
	q := fmt.Sprintf("latitude=%.5f&longitude=%.5f&timezone=auto", cfg.Lat, cfg.Lon)

	var forecast struct {
		Current struct {
			Temp        *float64 `json:"temperature_2m"`
			Apparent    *float64 `json:"apparent_temperature"`
			WeatherCode *int     `json:"weather_code"`
		} `json:"current"`
		Daily struct {
			Max []*float64 `json:"temperature_2m_max"`
			Min []*float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	fURL := "https://api.open-meteo.com/v1/forecast?current=temperature_2m,apparent_temperature,weather_code&daily=temperature_2m_max,temperature_2m_min&forecast_days=1&" + q
	if err := w.getJSON(ctx, fURL, &forecast); err != nil {
		return nil, err
	}

	var air struct {
		Current struct {
			AQI   *float64 `json:"european_aqi"`
			PM25  *float64 `json:"pm2_5"`
			PM10  *float64 `json:"pm10"`
			Ozone *float64 `json:"ozone"`
		} `json:"current"`
	}
	aURL := "https://air-quality-api.open-meteo.com/v1/air-quality?current=european_aqi,pm2_5,pm10,ozone&" + q
	_ = w.getJSON(ctx, aURL, &air) // AQI is optional if forecast succeeds

	snap := &WeatherSnapshot{
		City:    cfg.City,
		Code:    intOr(forecast.Current.WeatherCode, -1),
		Temp:    roundPtr(forecast.Current.Temp),
		Feels:   roundPtr(forecast.Current.Apparent),
		High:    roundSlice0(forecast.Daily.Max),
		Low:     roundSlice0(forecast.Daily.Min),
		AQI:     roundPtr(air.Current.AQI),
		PM25:    roundPtr(air.Current.PM25),
		PM10:    roundPtr(air.Current.PM10),
		Ozone:   roundPtr(air.Current.Ozone),
		Updated: time.Now().Unix(),
		Lat:     cfg.Lat,
		Lon:     cfg.Lon,
	}
	return snap, nil
}

func (w *WeatherCollector) getJSON(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

func (w *WeatherCollector) loadCache() {
	if w.cachePath == "" {
		return
	}
	raw, err := os.ReadFile(w.cachePath)
	if err != nil {
		return
	}
	var snap WeatherSnapshot
	if err := json.Unmarshal(raw, &snap); err == nil && snap.Updated > 0 {
		w.snapshot = &snap
	}
}

func (w *WeatherCollector) saveCache(snap *WeatherSnapshot) {
	if w.cachePath == "" || snap == nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(w.cachePath), 0o755)
	if raw, err := json.Marshal(snap); err == nil {
		_ = os.WriteFile(w.cachePath, raw, 0o644)
	}
}

type GeoResult struct {
	Name    string  `json:"name"`
	Country string  `json:"country"`
	Admin1  string  `json:"admin1"`
	Lat     float64 `json:"latitude"`
	Lon     float64 `json:"longitude"`
}

func SearchCity(ctx context.Context, name string) ([]GeoResult, error) {
	u := "https://geocoding-api.open-meteo.com/v1/search?count=5&language=zh&name=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Results []GeoResult `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.Results, nil
}

func intOr(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}

func roundPtr(p *float64) int {
	if p == nil {
		return -1
	}
	return int(math.Round(*p))
}

func roundSlice0(s []*float64) int {
	if len(s) == 0 {
		return -1
	}
	return roundPtr(s[0])
}
