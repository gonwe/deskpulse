package metrics

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"math"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gonwe/deskpulse/daemon/internal/config"
)

type QuotaItem struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Window    string `json:"window"`
	Remaining int    `json:"remaining"` // 0..100, -1 if unavailable
	ResetsAt  int64  `json:"resets_at"` // epoch ms, 0 if unknown
}

type QuotaSnapshot struct {
	Enabled   bool       `json:"enabled"`
	Primary   *QuotaItem `json:"primary,omitempty"`
	Secondary *QuotaItem `json:"secondary,omitempty"`
}

type QuotaCollector struct {
	mu       sync.RWMutex
	snapshot QuotaSnapshot
	notifyCh chan struct{}
}

func NewQuotaCollector() *QuotaCollector {
	return &QuotaCollector{
		notifyCh: make(chan struct{}, 1),
	}
}

func (q *QuotaCollector) TriggerRefresh() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

func (q *QuotaCollector) Get() QuotaSnapshot {
	q.mu.RLock()
	defer q.mu.RUnlock()
	cp := q.snapshot
	if cp.Primary != nil {
		p := *cp.Primary
		cp.Primary = &p
	}
	if cp.Secondary != nil {
		s := *cp.Secondary
		cp.Secondary = &s
	}
	return cp
}

func (q *QuotaCollector) Start(ctx context.Context, cfgFn func() config.QuotaConfig) {
	go func() {
		for {
			cfg := cfgFn()
			q.mu.Lock()
			q.snapshot.Enabled = cfg.Enabled
			q.mu.Unlock()

			snap := QuotaSnapshot{Enabled: cfg.Enabled}
			if cfg.Enabled {
				var wg sync.WaitGroup
				if cfg.Primary != "" {
					wg.Add(1)
					go func() {
						defer wg.Done()
						snap.Primary = collectProvider(ctx, cfg.Primary, cfg)
					}()
				}
				if cfg.Secondary != "" {
					wg.Add(1)
					go func() {
						defer wg.Done()
						snap.Secondary = collectProvider(ctx, cfg.Secondary, cfg)
					}()
				}
				wg.Wait()
			}
			q.mu.Lock()
			q.snapshot = snap
			q.mu.Unlock()

			wait := time.Duration(cfg.RefreshSec) * time.Second
			if wait < 15*time.Second {
				wait = 60 * time.Second
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-q.notifyCh:
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
}

func collectProvider(ctx context.Context, name string, cfg config.QuotaConfig) *QuotaItem {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "codex":
		return collectCodex(ctx, cfg.CodexPath)
	case "antigravity", "ag":
		return collectAntigravity(ctx, cfg.AntigravityPath)
	case "command", "custom":
		return collectCommand(ctx, cfg.Command)
	default:
		return nil
	}
}

func collectCodex(ctx context.Context, customPath string) *QuotaItem {
	item := &QuotaItem{ID: "codex", Label: "CODEX", Window: "5 小时剩余额度", Remaining: -1}
	bin := strings.TrimSpace(customPath)
	if bin == "" {
		var err error
		bin, err = exec.LookPath("codex")
		if err != nil {
			return item
		}
	}

	tctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()

	cmd := exec.CommandContext(tctx, bin, "app-server", "--listen", "stdio://")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return item
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return item
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return item
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReaderSize(stdout, 256*1024)
	send := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = stdin.Write(append(b, '\n'))
		return err
	}
	readResp := func(wantID int) (map[string]any, bool) {
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return nil, false
			}
			var msg map[string]any
			if err := json.Unmarshal(line, &msg); err != nil {
				continue
			}
			idVal, ok := msg["id"].(float64)
			if !ok || int(idVal) != wantID {
				continue
			}
			if _, hasErr := msg["error"]; hasErr {
				return nil, false
			}
			res, _ := msg["result"].(map[string]any)
			return res, true
		}
	}

	if err := send(map[string]any{
		"id":     1,
		"method": "initialize",
		"params": map[string]any{
			"clientInfo":   map[string]any{"name": "deskpulse", "version": "1.0.0"},
			"capabilities": map[string]any{"experimentalApi": true},
		},
	}); err != nil {
		return item
	}
	if _, ok := readResp(1); !ok {
		return item
	}
	_ = send(map[string]any{"method": "initialized"})
	if err := send(map[string]any{"id": 2, "method": "account/rateLimits/read", "params": nil}); err != nil {
		return item
	}
	res, ok := readResp(2)
	if !ok || res == nil {
		return item
	}

	limits := extractMap(extractMap(res["rateLimitsByLimitId"])["codex"])
	if len(limits) == 0 {
		limits = extractMap(res["rateLimits"])
	}
	if len(limits) == 0 {
		limits = res
	}
	primary := extractMap(limits["primary"])
	if used, ok := toFloat(primary["usedPercent"]); ok {
		rem := int(math.Round(clamp(100.0-used, 0, 100)))
		item.Remaining = rem
	}
	if resetMs, ok := toEpochMs(primary["resetsAt"]); ok {
		item.ResetsAt = resetMs
	}
	return item
}

func collectAntigravity(ctx context.Context, customPath string) *QuotaItem {
	item := &QuotaItem{ID: "antigravity", Label: "AG", Window: "模型剩余额度", Remaining: -1}
	bin := strings.TrimSpace(customPath)
	if bin == "" {
		var err error
		bin, err = exec.LookPath("agy")
		if err != nil {
			return item
		}
	}
	tctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, bin, "usage", "--json").Output()
	if err != nil {
		return item
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		return item
	}
	// Walk common fields for remaining percentage
	minRem := 101.0
	var earliestReset int64
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, k := range []string{"remainingPercent", "remaining_percent", "remainingFraction", "remaining_fraction"} {
				if val, ok := toFloat(x[k]); ok {
					pct := val
					if strings.Contains(strings.ToLower(k), "fraction") && pct <= 1.0 {
						pct *= 100.0
					}
					if pct >= 0 && pct <= 100 && pct < minRem {
						minRem = pct
					}
				}
			}
			for _, k := range []string{"resetsAt", "resetTime", "resets_at"} {
				if ms, ok := toEpochMs(x[k]); ok && ms > 0 {
					if earliestReset == 0 || ms < earliestReset {
						earliestReset = ms
					}
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(payload)
	if minRem <= 100 {
		item.Remaining = int(math.Round(minRem))
		item.ResetsAt = earliestReset
	}
	return item
}

func collectCommand(ctx context.Context, command string) *QuotaItem {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "sh", "-c", command).Output()
	if err != nil {
		return &QuotaItem{ID: "command", Label: "QUOTA", Remaining: -1}
	}
	var item QuotaItem
	item.ID = "command"
	item.Label = "QUOTA"
	item.Remaining = -1
	_ = json.Unmarshal(out, &item)
	return &item
}

func extractMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func toEpochMs(v any) (int64, bool) {
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli(), true
		}
	}
	if f, ok := toFloat(v); ok && f > 0 {
		if f < 10_000_000_000 {
			return int64(f * 1000), true
		}
		return int64(f), true
	}
	return 0, false
}
