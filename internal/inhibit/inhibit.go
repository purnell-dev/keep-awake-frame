// Package inhibit implements the sleep-inhibition backends Keep Awake Frame can
// use. Every backend here is reachable from a Flatpak sandbox without any
// Flathub linter exception:
//
//   - portal, portal-idle, portal-both: org.freedesktop.portal.Inhibit (the
//     portal bus is available to every sandbox by default).
//   - screensaver, pm-inhibit: legacy session-bus interfaces served on KDE by
//     kscreenlocker / PowerDevil; a Flatpak only needs --talk-name for them.
//   - wayland-idle: the Wayland idle-inhibit-unstable-v1 protocol on our own
//     window surface (handled by internal/window, not by this package).
//
// org.freedesktop.login1 (systemd-logind) is deliberately NOT implemented:
// it needs --system-talk-name=org.freedesktop.login1, which Flathub only
// grants as a policy exception because the Inhibit portal exists.
package inhibit

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

// Backend names accepted by --inhibit / KEEP_AWAKE_INHIBIT.
const (
	BackendPortal      = "portal"       // Inhibit portal, flags=4 (Suspend). v2 default.
	BackendPortalIdle  = "portal-idle"  // Inhibit portal, flags=8 (Idle).
	BackendPortalBoth  = "portal-both"  // Inhibit portal, flags=12 (Suspend|Idle).
	BackendScreenSaver = "screensaver"  // org.freedesktop.ScreenSaver.Inhibit
	BackendPMInhibit   = "pm-inhibit"   // org.freedesktop.PowerManagement.Inhibit
	BackendWaylandIdle = "wayland-idle" // zwp_idle_inhibit_manager_v1 on the main window
	BackendNone        = "none"         // hold nothing (baseline for A/B tests)
)

// DefaultBackends tries org.freedesktop.ScreenSaver (owned by Steam on the
// outer session bus on SteamOS/Steam Frame) together with the XDG Inhibit
// portal (served by KDE PowerDevil / GNOME on standard desktops). Group counts
// as held whenever at least one backend succeeds.
const DefaultBackends = BackendScreenSaver + "," + BackendPortal

// Known lists the backend names for help text.
var Known = []string{BackendPortal, BackendPortalIdle, BackendPortalBoth, BackendScreenSaver, BackendPMInhibit, BackendWaylandIdle, BackendNone}

// Lock is one inhibition mechanism.
type Lock interface {
	Name() string
	Acquire(reason string) error
	Release()
	Held() bool
	Close()
}

// ParseBackends parses a comma-separated backend list ("portal,screensaver").
func ParseBackends(spec string) ([]string, error) {
	if strings.TrimSpace(spec) == "" {
		spec = DefaultBackends
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(spec, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		ok := false
		for _, k := range Known {
			if k == name {
				ok = true
			}
		}
		if !ok {
			return nil, fmt.Errorf("unknown inhibit backend %q (known: %s)", name, strings.Join(Known, ", "))
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no inhibit backend selected")
	}
	return out, nil
}

// UsesWaylandIdle reports whether the backend list asks for the Wayland
// idle-inhibit protocol (which is tied to the main window's surface).
func UsesWaylandIdle(names []string) bool {
	for _, n := range names {
		if n == BackendWaylandIdle {
			return true
		}
	}
	return false
}

// NewDBusLocks builds the D-Bus based locks named in names. "wayland-idle" is
// skipped here because the window owns it; "none" produces no lock.
// sessionBus optionally overrides the session bus address ("" = default).
func NewDBusLocks(names []string, sessionBus string) []Lock {
	var locks []Lock
	for _, n := range names {
		switch n {
		case BackendPortal:
			locks = append(locks, &portalLock{name: n, flags: 4, bus: sessionBus})
		case BackendPortalIdle:
			locks = append(locks, &portalLock{name: n, flags: 8, bus: sessionBus})
		case BackendPortalBoth:
			locks = append(locks, &portalLock{name: n, flags: 12, bus: sessionBus})
		case BackendScreenSaver:
			locks = append(locks, &cookieLock{name: n, bus: sessionBus,
				dest: "org.freedesktop.ScreenSaver", path: "/org/freedesktop/ScreenSaver", iface: "org.freedesktop.ScreenSaver"})
		case BackendPMInhibit:
			locks = append(locks, &cookieLock{name: n, bus: sessionBus,
				dest: "org.freedesktop.PowerManagement.Inhibit", path: "/org/freedesktop/PowerManagement/Inhibit", iface: "org.freedesktop.PowerManagement.Inhibit"})
		}
	}
	return locks
}

func connectSession(addr string) (*dbus.Conn, error) {
	if addr != "" {
		return dbus.Connect(addr)
	}
	return dbus.ConnectSessionBus()
}

// ---------------------------------------------------------------- portal

// portalLock holds an org.freedesktop.portal.Inhibit request. The request is
// tied to this D-Bus connection, so closing the request (or process exit)
// releases it.
type portalLock struct {
	name  string
	flags uint32
	bus   string

	mu     sync.Mutex
	conn   *dbus.Conn
	handle dbus.ObjectPath
	held   bool
}

func (l *portalLock) Name() string { return l.name }

func (l *portalLock) Acquire(reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		return nil
	}
	if l.conn == nil || !l.conn.Connected() {
		conn, err := connectSession(l.bus)
		if err != nil {
			return fmt.Errorf("connect session bus: %w", err)
		}
		l.conn = conn
	}
	var handle dbus.ObjectPath
	err := l.conn.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").Call(
		"org.freedesktop.portal.Inhibit.Inhibit",
		0,
		"", // window identifier: empty, same as v2
		l.flags,
		map[string]dbus.Variant{"reason": dbus.MakeVariant(reason)},
	).Store(&handle)
	if err != nil {
		return fmt.Errorf("portal Inhibit(flags=%d): %w", l.flags, err)
	}
	l.handle = handle
	l.held = true
	return nil
}

func (l *portalLock) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.held {
		return
	}
	if l.conn != nil && l.handle != "" {
		_ = l.conn.Object("org.freedesktop.portal.Desktop", l.handle).Call("org.freedesktop.portal.Request.Close", 0).Err
	}
	l.handle = ""
	l.held = false
}

func (l *portalLock) Held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

func (l *portalLock) Close() {
	l.Release()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil {
		_ = l.conn.Close()
		l.conn = nil
	}
}

// ---------------------------------------------------------------- cookie APIs

// cookieLock holds a legacy cookie-based inhibition
// (org.freedesktop.ScreenSaver.Inhibit or
// org.freedesktop.PowerManagement.Inhibit). The cookie belongs to the calling
// connection, so closing the connection releases it.
type cookieLock struct {
	name  string
	bus   string
	dest  string
	path  dbus.ObjectPath
	iface string

	mu     sync.Mutex
	conn   *dbus.Conn
	cookie uint32
	held   bool
}

func (l *cookieLock) Name() string { return l.name }

func (l *cookieLock) Acquire(reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		return nil
	}
	if l.conn == nil || !l.conn.Connected() {
		conn, err := connectSession(l.bus)
		if err != nil {
			return fmt.Errorf("connect session bus: %w", err)
		}
		l.conn = conn
	}
	var cookie uint32
	err := l.conn.Object(l.dest, l.path).Call(l.iface+".Inhibit", 0, "Keep Awake Frame", reason).Store(&cookie)
	if err != nil {
		return fmt.Errorf("%s.Inhibit: %w", l.iface, err)
	}
	l.cookie = cookie
	l.held = true
	return nil
}

func (l *cookieLock) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.held {
		return
	}
	if l.conn != nil && l.conn.Connected() {
		_ = l.conn.Object(l.dest, l.path).Call(l.iface+".UnInhibit", 0, l.cookie).Err
	}
	l.held = false
}

func (l *cookieLock) Held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

func (l *cookieLock) Close() {
	l.Release()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil {
		_ = l.conn.Close()
		l.conn = nil
	}
}

// ---------------------------------------------------------------- group

// Group drives several locks together. It counts as held when at least one
// lock is held.
type Group struct {
	mu    sync.Mutex
	locks []Lock
	want  bool
	last  map[string]string // lock name -> "held" / "released" / error text
}

func NewGroup(locks []Lock) *Group {
	return &Group{locks: locks, last: map[string]string{}}
}

// SetWanted acquires or releases every lock so that the held state matches want.
// Failures are retried on the next call.
func (g *Group) SetWanted(want bool, reason string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.want = want
	for _, l := range g.locks {
		switch {
		case want && !l.Held():
			if err := l.Acquire(reason); err != nil {
				g.last[l.Name()] = "failed: " + err.Error()
			} else {
				g.last[l.Name()] = "held"
			}
		case !want && l.Held():
			l.Release()
			g.last[l.Name()] = "released"
		case want:
			g.last[l.Name()] = "held"
		default:
			g.last[l.Name()] = "released"
		}
	}
}

func (g *Group) Held() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, l := range g.locks {
		if l.Held() {
			return true
		}
	}
	return false
}

// Status returns a short per-lock status string.
func (g *Group) Status() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var parts []string
	for _, l := range g.locks {
		st := g.last[l.Name()]
		if st == "" {
			st = "idle"
		}
		parts = append(parts, l.Name()+": "+st)
	}
	return strings.Join(parts, "; ")
}

func (g *Group) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, l := range g.locks {
		l.Close()
	}
}
