package tray

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniPath      = dbus.ObjectPath("/StatusNotifierItem")
	menuPath     = dbus.ObjectPath("/MenuBar")
	sniIface     = "org.kde.StatusNotifierItem"
	menuIface    = "com.canonical.dbusmenu"
	watcherName  = "org.kde.StatusNotifierWatcher"
	watcherPath  = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherIface = "org.kde.StatusNotifierWatcher"
)

type StatusInfo struct {
	Connected bool
	Mode      string // auto, usb, wifi, off
	Route     string // USB, WIFI, LAN
	Model     string
	Battery   int
	Light     int // 0, 1, 2
	Font      int // 0=默认, 1=EVA, 2=工控
	Skin      int // 0=极简, 1=工控, 2=EVA, 3=矩阵
	Mic       bool
	Speaker   bool
}

type Callbacks struct {
	GetStatus    func() StatusInfo
	Launch       func()
	SetMode      func(mode string)
	SetLight     func(light int)
	SetFont      func(font int)
	SetSkin      func(skin int)
	OpenSettings func()
	Quit         func()
}

type ToolTip struct {
	IconName    string
	IconPixmap  []Pixmap
	Title       string
	Description string
}

type MenuItem struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type GroupProp struct {
	ID    int32
	Props map[string]dbus.Variant
}

type MenuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

type Tray struct {
	cb      Callbacks
	conn    *dbus.Conn
	busName string

	mu          sync.RWMutex
	sniProps    *prop.Properties
	menuProps   *prop.Properties
	revision    uint32
	lastStatus  StatusInfo
	lastState   State
	icons       map[State][]Pixmap
}

func Start(ctx context.Context, cb Callbacks) (*Tray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connect session bus: %w", err)
	}

	busName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		return nil, fmt.Errorf("request bus name %s failed: %v", busName, err)
	}

	t := &Tray{
		cb:       cb,
		conn:     conn,
		busName:  busName,
		revision: 1,
		icons: map[State][]Pixmap{
			StateStandby:   RenderIcon(StateStandby),
			StateConnected: RenderIcon(StateConnected),
			StateOff:       RenderIcon(StateOff),
		},
	}

	if err := t.export(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	t.registerWatcher()
	go t.watchAndPoll(ctx)
	return t, nil
}

func (t *Tray) export() error {
	sniObj := &sniHandler{t: t}
	menuObj := &menuHandler{t: t}

	if err := t.conn.Export(sniObj, sniPath, sniIface); err != nil {
		return err
	}
	if err := t.conn.Export(menuObj, menuPath, menuIface); err != nil {
		return err
	}

	st := t.cb.GetStatus()
	state := computeState(st)
	t.lastStatus = st
	t.lastState = state

	sniSpec := prop.Map{
		sniIface: {
			"Category":   {Value: "ApplicationStatus"},
			"Id":         {Value: "deskpulse"},
			"Title":      {Value: "DeskPulse"},
			"Status":     {Value: "Active"},
			"IconName":   {Value: ""},
			"IconPixmap": {Value: t.icons[state]},
			"ToolTip":    {Value: buildTooltip(st, t.icons[state])},
			"ItemIsMenu": {Value: false},
			"Menu":       {Value: menuPath},
		},
	}
	sniProps, err := prop.Export(t.conn, sniPath, sniSpec)
	if err != nil {
		return err
	}
	t.sniProps = sniProps

	menuSpec := prop.Map{
		menuIface: {
			"Version":       {Value: uint32(3)},
			"TextDirection": {Value: "ltr"},
			"Status":        {Value: "normal"},
			"IconThemePath": {Value: []string{}},
		},
	}
	menuProps, err := prop.Export(t.conn, menuPath, menuSpec)
	if err != nil {
		return err
	}
	t.menuProps = menuProps

	sniIntro := &introspect.Node{
		Name: string(sniPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: sniIface,
				Methods: introspect.Methods(sniObj),
				Properties: sniProps.Introspection(sniIface),
				Signals: []introspect.Signal{
					{Name: "NewIcon"},
					{Name: "NewToolTip"},
					{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
				},
			},
		},
	}
	if err := t.conn.Export(introspect.NewIntrospectable(sniIntro), sniPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	menuIntro := &introspect.Node{
		Name: string(menuPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: menuIface,
				Methods: introspect.Methods(menuObj),
				Properties: menuProps.Introspection(menuIface),
				Signals: []introspect.Signal{
					{
						Name: "LayoutUpdated",
						Args: []introspect.Arg{
							{Name: "revision", Type: "u"},
							{Name: "parent", Type: "i"},
						},
					},
				},
			},
		},
	}
	return t.conn.Export(introspect.NewIntrospectable(menuIntro), menuPath, "org.freedesktop.DBus.Introspectable")
}

func (t *Tray) registerWatcher() {
	obj := t.conn.Object(watcherName, watcherPath)
	call := obj.Call(watcherIface+".RegisterStatusNotifierItem", 0, t.busName)
	if call.Err != nil {
		log.Printf("tray: watcher not ready (%v); will retry when desktop tray appears", call.Err)
	} else {
		log.Printf("tray: registered system tray icon (%s)", t.busName)
	}
}

func (t *Tray) watchAndPoll(ctx context.Context) {
	defer func() {
		_, _ = t.conn.ReleaseName(t.busName)
		_ = t.conn.Close()
	}()

	_ = t.conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherName),
	)
	sigCh := make(chan *dbus.Signal, 8)
	t.conn.Signal(sigCh)

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case sig := <-sigCh:
			if sig != nil && len(sig.Body) >= 3 {
				if newOwner, ok := sig.Body[2].(string); ok && newOwner != "" {
					t.registerWatcher()
				}
			}
		case <-ticker.C:
			t.Refresh()
		}
	}
}

func (t *Tray) Refresh() {
	st := t.cb.GetStatus()
	state := computeState(st)

	t.mu.Lock()
	changed := st != t.lastStatus
	stateChanged := state != t.lastState
	if !changed && !stateChanged {
		t.mu.Unlock()
		return
	}
	t.lastStatus = st
	t.lastState = state
	t.revision++
	rev := t.revision
	t.mu.Unlock()

	pix := t.icons[state]
	if stateChanged {
		t.sniProps.SetMust(sniIface, "IconPixmap", pix)
		_ = t.conn.Emit(sniPath, sniIface+".NewIcon")
	}
	t.sniProps.SetMust(sniIface, "ToolTip", buildTooltip(st, pix))
	_ = t.conn.Emit(sniPath, sniIface+".NewToolTip")
	_ = t.conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
}

func computeState(st StatusInfo) State {
	if st.Mode == "off" {
		return StateOff
	}
	if st.Connected {
		return StateConnected
	}
	return StateStandby
}

func buildTooltip(st StatusInfo, pix []Pixmap) ToolTip {
	var desc string
	if st.Mode == "off" {
		desc = "已停用（点击图标打开设置或右键恢复）"
	} else if st.Connected {
		route := st.Route
		if route == "" {
			route = "USB"
		}
		desc = fmt.Sprintf("已连接 (%s)", route)
		if st.Model != "" {
			desc += " · " + st.Model
		}
		if st.Battery >= 0 {
			desc += fmt.Sprintf(" · 电量 %d%%", st.Battery)
		}
		if st.Mic {
			desc += " · 麦克风开"
		}
		if st.Speaker {
			desc += " · 扬声器开"
		}
	} else {
		desc = fmt.Sprintf("待机 (%s) · 等待手机连接（左键打开设置）", st.Mode)
	}
	return ToolTip{
		IconName:    "",
		IconPixmap:  pix,
		Title:       "DeskPulse 手机仪表盘",
		Description: desc,
	}
}

// --- StatusNotifierItem methods ---

type sniHandler struct{ t *Tray }

func (h *sniHandler) Activate(x, y int32) *dbus.Error {
	if h.t.cb.OpenSettings != nil {
		go h.t.cb.OpenSettings()
	}
	return nil
}

func (h *sniHandler) SecondaryActivate(x, y int32) *dbus.Error {
	if h.t.cb.Launch != nil {
		go h.t.cb.Launch()
	}
	return nil
}

func (h *sniHandler) ContextMenu(x, y int32) *dbus.Error { return nil }
func (h *sniHandler) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

// --- com.canonical.dbusmenu methods ---

const (
	idStatusHeader = 1
	idLaunch       = 2
	idSep1         = 3
	idModeMenu     = 10
	idModeAuto     = 11
	idModeUSB      = 12
	idModeWifi     = 13
	idModeOff      = 14
	idLightMenu    = 20
	idLightStd     = 21
	idLightEye     = 22
	idLightNight   = 23
	idFontMenu     = 25
	idFontDefault  = 26
	idFontEVA      = 27
	idFontInd      = 28
	idSkinMenu     = 40
	idSkinMinimal  = 41
	idSkinInd      = 42
	idSkinEVA      = 43
	idSkinMatrix   = 44
	idSep2         = 30
	idSettings     = 31
	idQuit         = 32
)

type menuHandler struct{ t *Tray }

func (h *menuHandler) buildMenu() (uint32, MenuItem) {
	h.t.mu.RLock()
	st := h.t.lastStatus
	rev := h.t.revision
	h.t.mu.RUnlock()

	statusLabel := "○ 待机 · 等待手机连接"
	if st.Mode == "off" {
		statusLabel = "⏸ 已停用"
	} else if st.Connected {
		route := st.Route
		if route == "" {
			route = "USB"
		}
		statusLabel = fmt.Sprintf("● 已连接 %s", route)
		if st.Battery >= 0 {
			statusLabel += fmt.Sprintf(" · %d%%", st.Battery)
		}
	}

	radio := func(id int32, label string, checked bool) dbus.Variant {
		state := int32(0)
		if checked {
			state = 1
		}
		return dbus.MakeVariant(MenuItem{
			ID: id,
			Props: map[string]dbus.Variant{
				"label":        dbus.MakeVariant(label),
				"enabled":      dbus.MakeVariant(true),
				"visible":      dbus.MakeVariant(true),
				"toggle-type":  dbus.MakeVariant("radio"),
				"toggle-state": dbus.MakeVariant(state),
			},
		})
	}
	sep := func(id int32) dbus.Variant {
		return dbus.MakeVariant(MenuItem{
			ID: id,
			Props: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("separator"),
				"visible": dbus.MakeVariant(true),
			},
		})
	}
	action := func(id int32, label string, enabled bool, icon string) dbus.Variant {
		props := map[string]dbus.Variant{
			"label":   dbus.MakeVariant(label),
			"enabled": dbus.MakeVariant(enabled),
			"visible": dbus.MakeVariant(true),
		}
		if icon != "" {
			props["icon-name"] = dbus.MakeVariant(icon)
		}
		return dbus.MakeVariant(MenuItem{ID: id, Props: props})
	}

	modeSub := dbus.MakeVariant(MenuItem{
		ID: idModeMenu,
		Props: map[string]dbus.Variant{
			"label":            dbus.MakeVariant("连接模式"),
			"enabled":          dbus.MakeVariant(true),
			"visible":          dbus.MakeVariant(true),
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			radio(idModeAuto, "自动（USB 优先）", st.Mode == "auto"),
			radio(idModeUSB, "仅 USB (ADB)", st.Mode == "usb"),
			radio(idModeWifi, "仅无线", st.Mode == "wifi"),
			radio(idModeOff, "停用连接", st.Mode == "off"),
		},
	})

	lightSub := dbus.MakeVariant(MenuItem{
		ID: idLightMenu,
		Props: map[string]dbus.Variant{
			"label":            dbus.MakeVariant("手机显示模式"),
			"enabled":          dbus.MakeVariant(true),
			"visible":          dbus.MakeVariant(true),
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			radio(idLightStd, "标准", st.Light == 0),
			radio(idLightEye, "护眼", st.Light == 1),
			radio(idLightNight, "夜间", st.Light == 2),
		},
	})

	fontSub := dbus.MakeVariant(MenuItem{
		ID: idFontMenu,
		Props: map[string]dbus.Variant{
			"label":            dbus.MakeVariant("手机字体"),
			"enabled":          dbus.MakeVariant(true),
			"visible":          dbus.MakeVariant(true),
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			radio(idFontDefault, "默认", st.Font == 0),
			radio(idFontEVA, "EVA 风格", st.Font == 1),
			radio(idFontInd, "工控风格", st.Font == 2),
		},
	})

	skinSub := dbus.MakeVariant(MenuItem{
		ID: idSkinMenu,
		Props: map[string]dbus.Variant{
			"label":            dbus.MakeVariant("面板皮肤"),
			"enabled":          dbus.MakeVariant(true),
			"visible":          dbus.MakeVariant(true),
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			radio(idSkinMinimal, "极简", st.Skin == 0),
			radio(idSkinInd, "工控 HMI", st.Skin == 1),
			radio(idSkinEVA, "EVA NERV", st.Skin == 2),
			radio(idSkinMatrix, "矩阵终端", st.Skin == 3),
		},
	})

	root := MenuItem{
		ID: 0,
		Props: map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			action(idStatusHeader, statusLabel, false, ""),
			action(idLaunch, "唤醒 / 启动手机仪表盘", st.Mode != "off", "media-playback-start"),
			sep(idSep1),
			modeSub,
			lightSub,
			fontSub,
			skinSub,
			sep(idSep2),
			action(idSettings, "打开设置与状态面板...", true, "configure"),
			action(idQuit, "退出 DeskPulse", true, "application-exit"),
		},
	}
	return rev, root
}

func findMenuItem(item MenuItem, id int32) (MenuItem, bool) {
	if item.ID == id {
		return item, true
	}
	for _, ch := range item.Children {
		if sub, ok := ch.Value().(MenuItem); ok {
			if found, ok := findMenuItem(sub, id); ok {
				return found, true
			}
		}
	}
	return MenuItem{}, false
}

func (h *menuHandler) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, MenuItem, *dbus.Error) {
	rev, root := h.buildMenu()
	if parentID == 0 {
		return rev, root, nil
	}
	if sub, ok := findMenuItem(root, parentID); ok {
		return rev, sub, nil
	}
	return rev, MenuItem{ID: parentID, Props: map[string]dbus.Variant{}}, nil
}

func (h *menuHandler) GetGroupProperties(ids []int32, propertyNames []string) ([]GroupProp, *dbus.Error) {
	_, root := h.buildMenu()
	out := make([]GroupProp, 0, len(ids))
	for _, id := range ids {
		if item, ok := findMenuItem(root, id); ok {
			out = append(out, GroupProp{ID: id, Props: item.Props})
		}
	}
	return out, nil
}

func (h *menuHandler) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	_, root := h.buildMenu()
	if item, ok := findMenuItem(root, id); ok {
		if v, exists := item.Props[name]; exists {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func (h *menuHandler) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	switch id {
	case idLaunch:
		if h.t.cb.Launch != nil {
			go h.t.cb.Launch()
		}
	case idModeAuto:
		h.setMode("auto")
	case idModeUSB:
		h.setMode("usb")
	case idModeWifi:
		h.setMode("wifi")
	case idModeOff:
		h.setMode("off")
	case idLightStd:
		h.setLight(0)
	case idLightEye:
		h.setLight(1)
	case idLightNight:
		h.setLight(2)
	case idFontDefault:
		h.setFont(0)
	case idFontEVA:
		h.setFont(1)
	case idFontInd:
		h.setFont(2)
	case idSkinMinimal:
		h.setSkin(0)
	case idSkinInd:
		h.setSkin(1)
	case idSkinEVA:
		h.setSkin(2)
	case idSkinMatrix:
		h.setSkin(3)
	case idSettings:
		if h.t.cb.OpenSettings != nil {
			go h.t.cb.OpenSettings()
		}
	case idQuit:
		if h.t.cb.Quit != nil {
			go h.t.cb.Quit()
		}
	}
	return nil
}

func (h *menuHandler) EventGroup(events []MenuEvent) ([]int32, *dbus.Error) {
	for _, ev := range events {
		_ = h.Event(ev.ID, ev.EventID, ev.Data, ev.Timestamp)
	}
	return nil, nil
}

func (h *menuHandler) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (h *menuHandler) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return nil, nil, nil
}

func (h *menuHandler) setMode(m string) {
	if h.t.cb.SetMode != nil {
		go func() {
			h.t.cb.SetMode(m)
			h.t.Refresh()
		}()
	}
}

func (h *menuHandler) setLight(v int) {
	if h.t.cb.SetLight != nil {
		go func() {
			h.t.cb.SetLight(v)
			h.t.Refresh()
		}()
	}
}

func (h *menuHandler) setFont(v int) {
	if h.t.cb.SetFont != nil {
		go func() {
			h.t.cb.SetFont(v)
			h.t.Refresh()
		}()
	}
}

func (h *menuHandler) setSkin(v int) {
	if h.t.cb.SetSkin != nil {
		go func() {
			h.t.cb.SetSkin(v)
			h.t.Refresh()
		}()
	}
}
