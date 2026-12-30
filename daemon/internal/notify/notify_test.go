package notify

import (
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/gonwe/deskpulse/daemon/internal/config"
)

func TestCleanTextAndTruncate(t *testing.T) {
	got := cleanText("<b>微信</b><br/>张三：&lt;你好&gt;\n  世界  ")
	want := "微信 张三：<你好> 世界"
	if got != want {
		t.Fatalf("cleanText = %q, want %q", got, want)
	}
	if tr := truncateRunes("你好世界测试文本", 5); tr != "你好世界…" {
		t.Fatalf("truncateRunes = %q", tr)
	}
}

func TestHandleMessageFiltersAndDedup(t *testing.T) {
	var pushed []Item
	w := NewWatcher(func() config.NotifyConfig {
		return config.NotifyConfig{
			Enabled:    true,
			MinUrgency: 0,
			RespectDND: false,
			IgnoreApps: []string{"noisyapp"},
		}
	}, func(it Item) {
		pushed = append(pushed, it)
	})

	makeMsg := func(app, sum, body string, hints map[string]dbus.Variant) *dbus.Message {
		return &dbus.Message{
			Type: dbus.TypeMethodCall,
			Headers: map[dbus.HeaderField]dbus.Variant{
				dbus.FieldInterface: dbus.MakeVariant("org.freedesktop.Notifications"),
				dbus.FieldMember:    dbus.MakeVariant("Notify"),
			},
			Body: []any{app, uint32(0), "", sum, body, []string{}, hints, int32(-1)},
		}
	}

	// Normal message
	w.handleMessage(makeMsg("WeChat", "新消息", "<b>晚上吃饭吗？</b>", map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(byte(1)),
	}), nil)
	// Duplicate within 2s should be dropped
	w.handleMessage(makeMsg("WeChat", "新消息", "<b>晚上吃饭吗？</b>", map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(byte(1)),
	}), nil)
	// Ignored app should be dropped
	w.handleMessage(makeMsg("NoisyApp", "Hi", "Ignore me", nil), nil)
	// OSD hint should be dropped
	w.handleMessage(makeMsg("plasmashell", "Volume", "50%", map[string]dbus.Variant{
		"x-kde-osd": dbus.MakeVariant(true),
	}), nil)

	if len(pushed) != 1 {
		t.Fatalf("expected 1 pushed notification, got %d: %+v", len(pushed), pushed)
	}
	if pushed[0].App != "WeChat" || pushed[0].Summary != "新消息" || pushed[0].Body != "晚上吃饭吗？" {
		t.Fatalf("unexpected item: %+v", pushed[0])
	}
}
