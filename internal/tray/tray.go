package tray

import (
	"fmt"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/branpurn/keep-awake-frame/internal/icons"
)

const (
	sniPath      = dbus.ObjectPath("/StatusNotifierItem")
	menuPath     = dbus.ObjectPath("/MenuBar")
	sniInterface = "org.kde.StatusNotifierItem"
	menuIface    = "com.canonical.dbusmenu"
)

const (
	menuRoot        int32 = 0
	menuStatus      int32 = 1
	menuSep1        int32 = 2
	menuToggle      int32 = 3
	menuBlankNow    int32 = 4
	menuSep2        int32 = 5
	menuTimeoutSub  int32 = 6
	menuTimeout1    int32 = 11
	menuTimeout5    int32 = 12
	menuTimeout10   int32 = 13
	menuTimeout15   int32 = 14
	menuTimeout0    int32 = 15
	menuAutostart   int32 = 7
	menuSep3        int32 = 8
	menuQuit        int32 = 9
)

type ToolTip struct {
	IconName    string
	IconPixmap  []icons.Pixmap
	Title       string
	Description string
}

type Snapshot struct {
	State              icons.State
	Enabled            bool
	OnAC               bool
	PanelsBlanked      bool
	Inhibiting         bool
	BatteryCapacity    int
	BatteryStatus      string
	CurrentBrightness  int
	MaxBrightness      int
	IdleTimeoutMinutes int
	StartOnLogin       bool
}

type Callbacks struct {
	OnToggleEnabled func()
	OnBlankOrWake   func()
	OnSetTimeout    func(minutes int)
	OnToggleAuto    func()
	OnQuit          func()
}

type Tray struct {
	mu       sync.Mutex
	conn     *dbus.Conn
	busName  string
	sniProps *prop.Properties
	menuRev  uint32
	snap     Snapshot
	cb       Callbacks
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
	t.mu.Lock()
	conn := t.conn
	t.conn = nil
	t.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (t *Tray) Update(snap Snapshot) {
	t.mu.Lock()
	if t.conn == nil {
		t.mu.Unlock()
		return
	}
	t.snap = snap
	t.menuRev++
	rev := t.menuRev
	conn := t.conn
	props := t.sniProps
	t.mu.Unlock()

	if props != nil {
		props.SetMust(sniInterface, "IconPixmap", icons.ForState(snap.State))
		props.SetMust(sniInterface, "ToolTip", buildToolTip(snap))
		props.SetMust(sniInterface, "Status", "Active")
	}

	_ = conn.Emit(sniPath, sniInterface+".NewIcon")
	_ = conn.Emit(sniPath, sniInterface+".NewToolTip")
	_ = conn.Emit(sniPath, sniInterface+".NewStatus", "Active")
	_ = conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, menuRoot)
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

func (h *sniHandler) Activate(x, y int32) *dbus.Error {
	if h.t.cb.OnToggleEnabled != nil {
		go h.t.cb.OnToggleEnabled()
	}
	return nil
}

func (h *sniHandler) SecondaryActivate(x, y int32) *dbus.Error {
	if h.t.cb.OnBlankOrWake != nil {
		go h.t.cb.OnBlankOrWake()
	}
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

	if parentID == menuTimeoutSub {
		return rev, buildTimeoutSubmenu(snap), nil
	}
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
	case menuBlankNow:
		if cb.OnBlankOrWake != nil {
			go cb.OnBlankOrWake()
		}
	case menuTimeout1:
		if cb.OnSetTimeout != nil {
			go cb.OnSetTimeout(1)
		}
	case menuTimeout5:
		if cb.OnSetTimeout != nil {
			go cb.OnSetTimeout(5)
		}
	case menuTimeout10:
		if cb.OnSetTimeout != nil {
			go cb.OnSetTimeout(10)
		}
	case menuTimeout15:
		if cb.OnSetTimeout != nil {
			go cb.OnSetTimeout(15)
		}
	case menuTimeout0:
		if cb.OnSetTimeout != nil {
			go cb.OnSetTimeout(0)
		}
	case menuAutostart:
		if cb.OnToggleAuto != nil {
			go cb.OnToggleAuto()
		}
	case menuQuit:
		if cb.OnQuit != nil {
			go cb.OnQuit()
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
	title := "Keep Awake Frame"
	var desc string
	bat := ""
	if snap.BatteryCapacity >= 0 {
		bat = fmt.Sprintf(" • Battery %d%%", snap.BatteryCapacity)
	}

	switch snap.State {
	case icons.StateActiveAC:
		desc = fmt.Sprintf("Active on AC (sleep blocked)%s\nLeft-click to disable • Middle-click to blank panels", bat)
	case icons.StatePanelsBlanked:
		desc = fmt.Sprintf("Active on AC — HMD Panels Off%s\nPress any keyboard key or controller button to wake", bat)
	case icons.StateOnBattery:
		desc = fmt.Sprintf("On Battery (normal SteamOS sleep)%s\nPlug in USB-C power to keep desktop awake", bat)
	case icons.StateDisabled:
		desc = fmt.Sprintf("Disabled (normal SteamOS sleep)%s\nLeft-click to enable", bat)
	}

	return ToolTip{
		IconName:    "",
		IconPixmap:  icons.ForState(snap.State),
		Title:       title,
		Description: desc,
	}
}

func statusLabel(snap Snapshot) string {
	var stateStr string
	switch snap.State {
	case icons.StateActiveAC:
		stateStr = "Active on AC (Sleep Blocked)"
	case icons.StatePanelsBlanked:
		stateStr = "Panels Off • Awake on AC"
	case icons.StateOnBattery:
		stateStr = "On Battery (Normal Sleep)"
	case icons.StateDisabled:
		stateStr = "Disabled"
	}
	extra := ""
	if snap.BatteryCapacity >= 0 {
		extra += fmt.Sprintf(" • %d%%", snap.BatteryCapacity)
	}
	if snap.CurrentBrightness >= 0 {
		if snap.CurrentBrightness == 0 {
			extra += " • Backlight Off"
		} else {
			extra += fmt.Sprintf(" • Backlight %d/%d", snap.CurrentBrightness, snap.MaxBrightness)
		}
	}
	return stateStr + extra
}

func buildRootMenu(snap Snapshot) menuItem {
	blankLabel := "Blank Panels Now"
	if snap.PanelsBlanked {
		blankLabel = "Wake Panels Now"
	}

	timeoutLabel := "Panel Idle Timeout (Never)"
	if snap.IdleTimeoutMinutes > 0 {
		timeoutLabel = fmt.Sprintf("Panel Idle Timeout (%d min)", snap.IdleTimeoutMinutes)
	}

	toggleState := int32(0)
	if snap.Enabled {
		toggleState = 1
	}
	autoState := int32(0)
	if snap.StartOnLogin {
		autoState = 1
	}

	timeoutSub := buildTimeoutSubmenu(snap)
	timeoutSub.Props["label"] = dbus.MakeVariant(timeoutLabel)

	children := []dbus.Variant{
		dbus.MakeVariant(menuItem{
			ID: menuStatus,
			Props: map[string]dbus.Variant{
				"label":   dbus.MakeVariant(statusLabel(snap)),
				"enabled": dbus.MakeVariant(false),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(menuItem{
			ID: menuSep1,
			Props: map[string]dbus.Variant{
				"type": dbus.MakeVariant("separator"),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(menuItem{
			ID: menuToggle,
			Props: map[string]dbus.Variant{
				"label":        dbus.MakeVariant("Keep Awake on AC"),
				"toggle-type":  dbus.MakeVariant("checkmark"),
				"toggle-state": dbus.MakeVariant(toggleState),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(menuItem{
			ID: menuBlankNow,
			Props: map[string]dbus.Variant{
				"label":   dbus.MakeVariant(blankLabel),
				"enabled": dbus.MakeVariant(snap.CurrentBrightness >= 0),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(menuItem{
			ID: menuSep2,
			Props: map[string]dbus.Variant{
				"type": dbus.MakeVariant("separator"),
			},
			Children: []dbus.Variant{},
		}),
		dbus.MakeVariant(timeoutSub),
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
			ID: menuSep3,
			Props: map[string]dbus.Variant{
				"type": dbus.MakeVariant("separator"),
			},
			Children: []dbus.Variant{},
		}),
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

func buildTimeoutSubmenu(snap Snapshot) menuItem {
	opt := func(id int32, label string, mins int) dbus.Variant {
		st := int32(0)
		if snap.IdleTimeoutMinutes == mins {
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

	return menuItem{
		ID: menuTimeoutSub,
		Props: map[string]dbus.Variant{
			"label":            dbus.MakeVariant("Panel Idle Timeout"),
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			opt(menuTimeout1, "1 minute", 1),
			opt(menuTimeout5, "5 minutes", 5),
			opt(menuTimeout10, "10 minutes", 10),
			opt(menuTimeout15, "15 minutes", 15),
			opt(menuTimeout0, "Never (manual only)", 0),
		},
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
