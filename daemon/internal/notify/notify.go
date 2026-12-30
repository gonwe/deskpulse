package notify

import (
	"context"
	"html"
	"log"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/gonwe/deskpulse/daemon/internal/config"
)

const maxHistory = 20

// Item represents a single captured desktop notification.
type Item struct {
	ID      int64  `json:"id"`
	App     string `json:"app"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
	Urgency int    `json:"urgency"` // 0=low, 1=normal, 2=critical
	TS      int64  `json:"ts"`      // unix seconds
}

// Watcher listens to org.freedesktop.Notifications.Notify calls on the user session D-Bus
// (covering KDE Plasma 6 and all freedesktop-compliant desktops) without interfering with
// the desktop's own notification daemon.
type Watcher struct {
	getCfg   func() config.NotifyConfig
	onNotify func(Item)

	mu        sync.RWMutex
	items     []Item
	nextID    atomic.Int64
	lastKey   string
	lastAt    time.Time
	connected atomic.Bool
	lastErr   string
}

func NewWatcher(getCfg func() config.NotifyConfig, onNotify func(Item)) *Watcher {
	return &Watcher{
		getCfg:   getCfg,
		onNotify: onNotify,
	}
}

func (w *Watcher) Start(ctx context.Context) {
	go w.loop(ctx)
}

func (w *Watcher) Connected() bool {
	return w.connected.Load()
}

func (w *Watcher) Recent(limit int) []Item {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if len(w.items) == 0 {
		return nil
	}
	if limit <= 0 || limit > len(w.items) {
		limit = len(w.items)
	}
	out := make([]Item, limit)
	copy(out, w.items[:limit])
	return out
}

func (w *Watcher) Clear() {
	w.mu.Lock()
	w.items = nil
	w.mu.Unlock()
	if w.onNotify != nil {
		w.onNotify(Item{})
	}
}

// Push injects a notification directly (used for test notifications or manual triggers).
func (w *Watcher) Push(app, summary, body string, urgency int) Item {
	if app == "" {
		app = "DeskPulse"
	}
	item := Item{
		ID:      w.nextID.Add(1),
		App:     truncateRunes(cleanText(app), 32),
		Summary: truncateRunes(cleanText(summary), 80),
		Body:    truncateRunes(cleanText(body), 180),
		Urgency: clampUrgency(urgency),
		TS:      time.Now().Unix(),
	}
	w.appendItem(item)
	if w.onNotify != nil {
		w.onNotify(item)
	}
	return item
}

func (w *Watcher) appendItem(item Item) {
	w.mu.Lock()
	w.items = append([]Item{item}, w.items...)
	if len(w.items) > maxHistory {
		w.items = w.items[:maxHistory]
	}
	w.mu.Unlock()
}

func (w *Watcher) loop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		err := w.runOnce(ctx)
		w.connected.Store(false)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			w.mu.Lock()
			w.lastErr = err.Error()
			w.mu.Unlock()
			log.Printf("notify: session D-Bus monitor disconnected (%v); retrying in 5s", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (w *Watcher) runOnce(ctx context.Context) error {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return err
	}
	defer conn.Close()

	if err := conn.Auth(nil); err != nil {
		return err
	}
	if err := conn.Hello(); err != nil {
		return err
	}

	rule := "type='method_call',interface='org.freedesktop.Notifications',member='Notify'"
	if err := conn.BusObject().Call("org.freedesktop.DBus.Monitoring.BecomeMonitor", 0, []string{rule}, uint32(0)).Store(); err != nil {
		// Fallback for older D-Bus daemons without Monitoring interface
		fallbackRule := "eavesdrop='true'," + rule
		if err2 := conn.BusObject().Call("org.freedesktop.DBus.AddMatch", 0, fallbackRule).Store(); err2 != nil {
			return err
		}
	}

	ch := make(chan *dbus.Message, 64)
	conn.Eavesdrop(ch)
	w.connected.Store(true)
	log.Printf("notify: watching KDE / freedesktop desktop notifications via D-Bus")

	// Query connection for checking KDE Do Not Disturb (Inhibited) property
	var queryConn *dbus.Conn
	if qc, qerr := dbus.SessionBusPrivate(); qerr == nil {
		if qc.Auth(nil) == nil && qc.Hello() == nil {
			queryConn = qc
			defer queryConn.Close()
		} else {
			_ = qc.Close()
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-ch:
			if !ok {
				return context.Canceled
			}
			w.handleMessage(msg, queryConn)
		}
	}
}

func (w *Watcher) handleMessage(msg *dbus.Message, queryConn *dbus.Conn) {
	if msg == nil || msg.Type != dbus.TypeMethodCall {
		return
	}
	iface, _ := msg.Headers[dbus.FieldInterface].Value().(string)
	member, _ := msg.Headers[dbus.FieldMember].Value().(string)
	if iface != "org.freedesktop.Notifications" || member != "Notify" {
		return
	}
	if len(msg.Body) < 7 {
		return
	}

	cfg := w.getCfg()
	if !cfg.Enabled {
		return
	}

	appName, _ := msg.Body[0].(string)
	summary, _ := msg.Body[3].(string)
	body, _ := msg.Body[4].(string)
	hints, _ := msg.Body[6].(map[string]dbus.Variant)

	if shouldSkipOSD(appName, summary, body, hints) {
		return
	}

	urgency := extractUrgency(hints)
	if urgency < cfg.MinUrgency {
		return
	}

	if isIgnoredApp(appName, cfg.IgnoreApps) {
		return
	}

	// Respect KDE Do Not Disturb (org.freedesktop.Notifications.Inhibited), except critical alerts
	if cfg.RespectDND && urgency < 2 && isKDEInhibited(queryConn) {
		return
	}

	appClean := truncateRunes(cleanText(appName), 32)
	sumClean := truncateRunes(cleanText(summary), 80)
	bodyClean := truncateRunes(cleanText(body), 180)
	if sumClean == "" && bodyClean == "" {
		return
	}
	if appClean == "" {
		appClean = "桌面通知"
	}
	if sumClean == "" {
		sumClean = appClean
	}

	// Deduplicate rapid duplicate notifications within 2 seconds
	dedupKey := appClean + "\x00" + sumClean + "\x00" + bodyClean
	now := time.Now()
	w.mu.Lock()
	dup := dedupKey == w.lastKey && now.Sub(w.lastAt) < 2*time.Second
	if !dup {
		w.lastKey = dedupKey
		w.lastAt = now
	}
	w.mu.Unlock()
	if dup {
		return
	}

	item := Item{
		ID:      w.nextID.Add(1),
		App:     appClean,
		Summary: sumClean,
		Body:    bodyClean,
		Urgency: urgency,
		TS:      now.Unix(),
	}
	w.appendItem(item)
	if w.onNotify != nil {
		w.onNotify(item)
	}
}

func isKDEInhibited(conn *dbus.Conn) bool {
	if conn == nil {
		return false
	}
	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	v, err := obj.GetProperty("org.freedesktop.Notifications.Inhibited")
	if err != nil {
		return false
	}
	inhibited, _ := v.Value().(bool)
	return inhibited
}

func extractUrgency(hints map[string]dbus.Variant) int {
	if hints == nil {
		return 1
	}
	v, ok := hints["urgency"]
	if !ok {
		return 1
	}
	switch x := v.Value().(type) {
	case byte:
		return clampUrgency(int(x))
	case int32:
		return clampUrgency(int(x))
	case uint32:
		return clampUrgency(int(x))
	case int64:
		return clampUrgency(int(x))
	default:
		return 1
	}
}

func clampUrgency(u int) int {
	if u < 0 {
		return 0
	}
	if u > 2 {
		return 2
	}
	return u
}

func shouldSkipOSD(appName, summary, body string, hints map[string]dbus.Variant) bool {
	if hints != nil {
		for _, k := range []string{"x-kde-osd", "synchronous", "x-canonical-private-synchronous", "private-synchronous"} {
			if _, ok := hints[k]; ok {
				return true
			}
		}
		if tv, ok := hints["transient"]; ok {
			if b, ok := tv.Value().(bool); ok && b && extractUrgency(hints) == 0 {
				return true
			}
		}
	}
	if strings.TrimSpace(summary) == "" && strings.TrimSpace(body) == "" {
		return true
	}
	return false
}

func isIgnoredApp(appName string, ignore []string) bool {
	if len(ignore) == 0 {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(appName))
	for _, pat := range ignore {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p != "" && (low == p || strings.Contains(low, p)) {
			return true
		}
	}
	return false
}

var (
	reBreakTag = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</li>`)
	reHTMLTag  = regexp.MustCompile(`<[^>]+>`)
	reSpaces   = regexp.MustCompile(`\s+`)
)

func cleanText(s string) string {
	if s == "" {
		return ""
	}
	s = reBreakTag.ReplaceAllString(s, " ")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = reSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
