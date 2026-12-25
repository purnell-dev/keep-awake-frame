package tray

import (
	"fmt"
	"log"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/purnell-dev/keep-awake-frame/internal/icons"
)

const (
	sniPath      = dbus.ObjectPath("/StatusNotifierItem")
	menuPath     = dbus.ObjectPath("/MenuBar")
	sniInterface = "org.kde.StatusNotifierItem"
	menuIface    = "com.canonical.dbusmenu"
)

const (
	menuRoot       int32 = 0
	menuStatus     int32 = 1
	menuSep1       int32 = 2
	menuToggle     int32 = 3
	menuModeAuto   int32 = 4
	menuModeAlways int32 = 5
	menuModeOff    int32 = 6
	menuSep2       int32 = 10
	menuAutostart  int32 = 7
	menuSep3       int32 = 8
	menuQuit       int32 = 9
	menuShowWindow int32 = 11
	menuStartHid   int32 = 12
)

type ToolTip struct {
	IconName    string
	IconPixmap  []icons.Pixmap
	Title       string
	Description string
}

type Snapshot struct {
	State           icons.State
	Mode            string // "auto", "always", "off"
	OnAC            bool
	PowerKnown      bool
	Inhibiting      bool
	BatteryCapacity int
	BatteryStatus   string
	StartOnLogin    bool
	StartHidden     bool
	WindowVisible   bool
}

type Callbacks struct {
	OnToggleEnabled func()
	OnSetMode       func(mode string)
	OnToggleAuto    func()
	OnQuit          func()
	OnToggleWindow  func() // left-click on the tray icon
	OnToggleHidden  func() // "Start hidden in tray" checkmark
}

type Tray struct {
	mu           sync.Mutex
	conn         *dbus.Conn
	busName      string
	sniProps     *prop.Properties
	disconnected bool
	menuRev      uint32
	snap         Snapshot
	cb           Callbacks
}

func Start(initial Snapshot, cb Callbacks) (*Tray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connect session bus: %w", err)
	}

	busName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("request dbus name: %w", err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		return nil, fmt.Errorf("dbus name %s already owned", busName)
	}

	t := &Tray{
		conn:    conn,
		busName: busName,
		menuRev: 1,
		snap:    initial,
		cb:      cb,
	}

	if err := t.exportSNI(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := t.exportMenu(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	// Register with KDE StatusNotifierWatcher
	watcher := conn.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher")
	if err := watcher.Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, busName).Err; err != nil {
		// Retry with object path in case host expects path
		_ = watcher.Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, string(sniPath)).Err
	}

	return t, nil
}

func (t *Tray) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	conn := t.conn
	t.conn = nil
	t.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// Update refreshes the tray icon, tooltip and menu to match snap.
//
// It never panics: if the session bus has gone away (for example when the
// nested desktop shuts down) the update is skipped and the tray is marked
// disconnected. godbus's prop.Properties.SetMust panics when emitting
// PropertiesChanged fails on a closed connection, which is what crashed v3 at
// tray.go:145 after the nested desktop's Wayland/D-Bus session ended.
func (t *Tray) Update(snap Snapshot) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.conn == nil || t.disconnected {
		t.mu.Unlock()
		return
	}
	t.snap = snap
	t.menuRev++
	rev := t.menuRev
	conn := t.conn
	props := t.sniProps
	t.mu.Unlock()

	if !conn.Connected() {
		t.markDisconnected("session bus connection closed")
		return
	}

	if props != nil {
		for _, p := range []struct {
			name string
			val  any
		}{
			{"IconPixmap", icons.ForState(snap.State)},
			{"ToolTip", buildToolTip(snap)},
			{"Status", "Active"},
		} {
			if err := setProp(props, p.name, p.val); err != nil {
				t.markDisconnected(fmt.Sprintf("update %s: %v", p.name, err))
				return
			}
		}
	}

	for _, err := range []error{
		conn.Emit(sniPath, sniInterface+".NewIcon"),
		conn.Emit(sniPath, sniInterface+".NewToolTip"),
		conn.Emit(sniPath, sniInterface+".NewStatus", "Active"),
		conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, menuRoot),
	} {
		if err != nil {
			t.markDisconnected(fmt.Sprintf("emit tray signal: %v", err))
			return
		}
	}
}

// setProp is prop.Properties.SetMust without the panic: any failure (including
// the panic SetMust raises when the bus connection is closed) is returned as
// an error.
func setProp(props *prop.Properties, name string, v any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	props.SetMust(sniInterface, name, v)
	return nil
}

func (t *Tray) markDisconnected(reason string) {
	t.mu.Lock()
	already := t.disconnected
	t.disconnected = true
	t.mu.Unlock()
	if !already {
		log.Printf("tray: %s; tray icon disabled", reason)
	}
}

// Disconnected reports whether the tray lost its session-bus connection (or
// was closed). A nil *Tray counts as disconnected.
func (t *Tray) Disconnected() bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == nil || t.disconnected {
		return true
	}
	return !t.conn.Connected()
}

func (t *Tray) exportSNI() error {
	sniObj := &sniHandler{t: t}
	if err := t.conn.Export(sniObj, sniPath, sniInterface); err != nil {
		return err
	}

	propsSpec := map[string]map[string]*prop.Prop{
		sniInterface: {
			"Category":   {Value: "SystemServices", Writable: false, Emit: prop.EmitTrue},
			"Id":         {Value: "keep-awake-frame", Writable: false, Emit: prop.EmitTrue},
			"Title":      {Value: "Keep Awake Frame", Writable: false, Emit: prop.EmitTrue},
			"Status":     {Value: "Active", Writable: false, Emit: prop.EmitTrue},
			"WindowId":   {Value: int32(0), Writable: false, Emit: prop.EmitFalse},
			"IconName":   {Value: "", Writable: false, Emit: prop.EmitTrue},
			"IconPixmap": {Value: icons.ForState(t.snap.State), Writable: false, Emit: prop.EmitTrue},
			"ItemIsMenu": {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Menu":       {Value: menuPath, Writable: false, Emit: prop.EmitFalse},
			"ToolTip":    {Value: buildToolTip(t.snap), Writable: false, Emit: prop.EmitTrue},
		},
	}

	p, err := prop.Export(t.conn, sniPath, propsSpec)
	if err != nil {
		return err
	}
	t.sniProps = p

	node := &introspect.Node{
		Name: string(sniPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       sniInterface,
				Methods:    introspect.Methods(sniObj),
				Properties: p.Introspection(sniInterface),
				Signals: []introspect.Signal{
					{Name: "NewTitle"},
					{Name: "NewIcon"},
					{Name: "NewToolTip"},
					{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
				},
			},
		},
	}
	return t.conn.Export(introspect.NewIntrospectable(node), sniPath, "org.freedesktop.DBus.Introspectable")
}

func (t *Tray) exportMenu() error {
	mObj := &menuHandler{t: t}
	if err := t.conn.Export(mObj, menuPath, menuIface); err != nil {
		return err
	}

	propsSpec := map[string]map[string]*prop.Prop{
		menuIface: {
			"Version":       {Value: uint32(3), Writable: false, Emit: prop.EmitFalse},
			"TextDirection": {Value: "ltr", Writable: false, Emit: prop.EmitFalse},
			"Status":        {Value: "normal", Writable: false, Emit: prop.EmitFalse},
			"IconThemePath": {Value: []string{}, Writable: false, Emit: prop.EmitFalse},
		},
	}
	p, err := prop.Export(t.conn, menuPath, propsSpec)
	if err != nil {
		return err
	}

	node := &introspect.Node{
		Name: string(menuPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       menuIface,
				Methods:    introspect.Methods(mObj),
				Properties: p.Introspection(menuIface),
				Signals: []introspect.Signal{
					{Name: "LayoutUpdated", Args: []introspect.Arg{
						{Name: "revision", Type: "u"},
						{Name: "parent", Type: "i"},
					}},
					{Name: "ItemsPropertiesUpdated", Args: []introspect.Arg{
						{Name: "updatedProps", Type: "a(ia{sv})"},
						{Name: "removedProps", Type: "a(ias)"},
					}},
				},
			},
		},
	}
	return t.conn.Export(introspect.NewIntrospectable(node), menuPath, "org.freedesktop.DBus.Introspectable")
}

type sniHandler struct {
	t *Tray
}

// Activate is left-click: it shows or hides the main window.
func (h *sniHandler) Activate(x, y int32) *dbus.Error {
	if h.t.cb.OnToggleWindow != nil {
		go h.t.cb.OnToggleWindow()
	} else if h.t.cb.OnToggleEnabled != nil {
		go h.t.cb.OnToggleEnabled()
	}
	return nil
}

func (h *sniHandler) SecondaryActivate(x, y int32) *dbus.Error {
	return nil
}

func (h *sniHandler) ContextMenu(x, y int32) *dbus.Error {
	return nil
}

func (h *sniHandler) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

// dbusmenu layout item: (ia{sv}av)
type menuItem struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type menuGroupProp struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuHandler struct {
	t *Tray
}

func (m *menuHandler) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, menuItem, *dbus.Error) {
	m.t.mu.Lock()
	snap := m.t.snap
	rev := m.t.menuRev
	m.t.mu.Unlock()

	return rev, buildRootMenu(snap), nil
}

func (m *menuHandler) GetGroupProperties(ids []int32, propertyNames []string) ([]menuGroupProp, *dbus.Error) {
	m.t.mu.Lock()
	snap := m.t.snap
	m.t.mu.Unlock()

	all := flattenMenuProps(buildRootMenu(snap))
	out := make([]menuGroupProp, 0, len(ids))
	for _, id := range ids {
		if props, ok := all[id]; ok {
			out = append(out, menuGroupProp{ID: id, Props: props})
		}
	}
	return out, nil
}

func (m *menuHandler) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.t.mu.Lock()
	snap := m.t.snap
	m.t.mu.Unlock()

	all := flattenMenuProps(buildRootMenu(snap))
	if props, ok := all[id]; ok {
		if v, exists := props[name]; exists {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func (m *menuHandler) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	cb := m.t.cb
	switch id {
	case menuToggle:
		if cb.OnToggleEnabled != nil {
			go cb.OnToggleEnabled()
		}
	case menuModeAuto, menuModeAlways, menuModeOff:
		if cb.OnSetMode != nil {
			mode := map[int32]string{menuModeAuto: "auto", menuModeAlways: "always", menuModeOff: "off"}[id]
			go cb.OnSetMode(mode)
		}
	case menuAutostart:
		if cb.OnToggleAuto != nil {
			go cb.OnToggleAuto()
		}
	case menuQuit:
		if cb.OnQuit != nil {
			go cb.OnQuit()
		}
	case menuShowWindow:
		if cb.OnToggleWindow != nil {
			go cb.OnToggleWindow()
		}
	case menuStartHid:
		if cb.OnToggleHidden != nil {
			go cb.OnToggleHidden()
		}
	}
	return nil
}

func (m *menuHandler) EventGroup(events []struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}) ([]int32, *dbus.Error) {
	for _, ev := range events {
		_ = m.Event(ev.ID, ev.EventID, ev.Data, ev.Timestamp)
	}
	return []int32{}, nil
}

func (m *menuHandler) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (m *menuHandler) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

func buildToolTip(snap Snapshot) ToolTip {
	bat := ""
	if snap.BatteryCapacity >= 0 {
		bat = fmt.Sprintf(" • Battery %d%%", snap.BatteryCapacity)
	}
	desc := statusLabel(snap) + bat + "\nLeft-click to show/hide the window • Right-click for options"
	return ToolTip{
		IconName:    "",
		IconPixmap:  icons.ForState(snap.State),
		Title:       "Keep Awake Frame",
		Description: desc,
	}
}

func statusLabel(snap Snapshot) string {
	switch {
	case snap.Mode == "off":
		return "Off (normal SteamOS sleep)"
	case snap.Inhibiting && snap.Mode == "always":
		return "Always On (sleep blocked)"
	case snap.Inhibiting:
		return "Auto: on AC (sleep blocked)"
	case !snap.PowerKnown:
		return "Auto: power state unknown (not blocking)"
	default:
		return "Auto: on battery (normal SteamOS sleep)"
	}
}

func radio(id int32, label string, selected bool) dbus.Variant {
	st := int32(0)
	if selected {
		st = 1
	}
	return dbus.MakeVariant(menuItem{
		ID: id,
		Props: map[string]dbus.Variant{
			"label":        dbus.MakeVariant(label),
			"toggle-type":  dbus.MakeVariant("radio"),
			"toggle-state": dbus.MakeVariant(st),
		},
		Children: []dbus.Variant{},
	})
}

func separator(id int32) dbus.Variant {
	return dbus.MakeVariant(menuItem{
		ID: id,
		Props: map[string]dbus.Variant{
			"type": dbus.MakeVariant("separator"),
		},
		Children: []dbus.Variant{},
	})
}

func buildRootMenu(snap Snapshot) menuItem {
	autoState := int32(0)
	if snap.StartOnLogin {
		autoState = 1
	}
	hiddenState := int32(0)
	if snap.StartHidden {
		hiddenState = 1
	}
	showLabel := "Show Window"
	if snap.WindowVisible {
		showLabel = "Hide Window"
	}
	children := []dbus.Variant{
		dbus.MakeVariant(menuItem{
			ID: menuShowWindow,
			Props: map[string]dbus.Variant{
				"label": dbus.MakeVariant(showLabel),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(menuItem{
			ID: menuStatus,
			Props: map[string]dbus.Variant{
				"label":   dbus.MakeVariant(statusLabel(snap)),
				"enabled": dbus.MakeVariant(false),
			},
			Children: []dbus.Variant{},
		}),
		separator(menuSep1),
		radio(menuModeAuto, "Auto (keep awake only on AC)", snap.Mode == "auto"),
		radio(menuModeAlways, "Always On", snap.Mode == "always"),
		radio(menuModeOff, "Off", snap.Mode == "off"),
		separator(menuSep2),
		dbus.MakeVariant(menuItem{
			ID: menuAutostart,
			Props: map[string]dbus.Variant{
				"label":        dbus.MakeVariant("Start on Login"),
				"toggle-type":  dbus.MakeVariant("checkmark"),
				"toggle-state": dbus.MakeVariant(autoState),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(menuItem{
			ID: menuStartHid,
			Props: map[string]dbus.Variant{
				"label":        dbus.MakeVariant("Start Hidden in Tray"),
				"toggle-type":  dbus.MakeVariant("checkmark"),
				"toggle-state": dbus.MakeVariant(hiddenState),
			},
			Children: []dbus.Variant{},
		}),
		separator(menuSep3),
		dbus.MakeVariant(menuItem{
			ID: menuQuit,
			Props: map[string]dbus.Variant{
				"label": dbus.MakeVariant("Quit Keep Awake Frame"),
			},
			Children: []dbus.Variant{},
		}),
	}
	return menuItem{
		ID: menuRoot,
		Props: map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: children,
	}
}

func flattenMenuProps(root menuItem) map[int32]map[string]dbus.Variant {
	out := map[int32]map[string]dbus.Variant{
		root.ID: root.Props,
	}
	for _, ch := range root.Children {
		if item, ok := ch.Value().(menuItem); ok {
			for k, v := range flattenMenuProps(item) {
				out[k] = v
			}
		}
	}
	return out
}
