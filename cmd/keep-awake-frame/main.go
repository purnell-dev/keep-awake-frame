package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/purnell-dev/keep-awake-frame/internal/config"
	"github.com/purnell-dev/keep-awake-frame/internal/icons"
	"github.com/purnell-dev/keep-awake-frame/internal/inhibit"
	"github.com/purnell-dev/keep-awake-frame/internal/power"
	"github.com/purnell-dev/keep-awake-frame/internal/tray"
	"github.com/purnell-dev/keep-awake-frame/internal/window"
)

const version = "3.0.0"

type App struct {
	mu       sync.Mutex
	cfg      config.Config
	pwr      power.Status
	pwrRead  *power.Reader
	lock     *inhibit.Group
	backends []string
	trayIcon *tray.Tray
	win      *window.Window
	cancel   context.CancelFunc
}

func runtimeDir() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return dir
}

func socketPath() string {
	return filepath.Join(runtimeDir(), fmt.Sprintf("keep-awake-frame-%d.sock", os.Getuid()))
}

// acquireSingleInstanceLock returns (nil, nil) when another instance is
// already running.
func acquireSingleInstanceLock() (*os.File, error) {
	lockPath := filepath.Join(runtimeDir(), fmt.Sprintf("keep-awake-frame-%d.lock", os.Getuid()))
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, nil
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return f, nil
}

// notifyRunningInstance asks the running instance to show its window (or hide
// it when minimized is requested).
func notifyRunningInstance(minimized bool) error {
	c, err := net.DialTimeout("unix", socketPath(), 2*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	msg := "show\n"
	if minimized {
		msg = "hide\n"
	}
	_, err = c.Write([]byte(msg))
	return err
}

func (a *App) serveControl() net.Listener {
	_ = os.Remove(socketPath())
	ln, err := net.Listen("unix", socketPath())
	if err != nil {
		log.Printf("control socket unavailable: %v", err)
		return nil
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 32)
			n, _ := c.Read(buf)
			_ = c.Close()
			switch strings.TrimSpace(string(buf[:n])) {
			case "show":
				log.Printf("second launch: showing main window")
				a.win.Show()
			case "hide":
				a.win.Hide()
			}
			a.pushUI()
		}
	}()
	return ln
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[keep-awake-frame] ")

	minimized := flag.Bool("minimized", false, "start hidden in the tray (used by autostart and the launcher script)")
	showFlag := flag.Bool("show", false, "start with the main window open (default for interactive launches)")
	inhibitFlag := flag.String("inhibit", "", "comma-separated sleep-inhibit methods to hold: "+strings.Join(inhibit.Known, ", ")+" (default: "+inhibit.DefaultBackends+", or $KEEP_AWAKE_INHIBIT)")
	sessionBus := flag.String("session-bus", "", "session bus address override for inhibit calls, e.g. unix:path=/run/user/1000/bus (default: $DBUS_SESSION_BUS_ADDRESS)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("Keep Awake Frame (for Linux-based HMDs)", version)
		return
	}

	spec := *inhibitFlag
	if spec == "" {
		spec = os.Getenv("KEEP_AWAKE_INHIBIT")
	}
	backends, err := inhibit.ParseBackends(spec)
	if err != nil {
		log.Fatalf("%v", err)
	}

	// Interactive launch (app menu / desktop icon) opens the window so the app
	// is a normal standalone GUI app. --minimized (autostart, launcher script)
	// starts in the tray only.
	startVisible := !*minimized
	if *showFlag {
		startVisible = true
	}

	lockFile, err := acquireSingleInstanceLock()
	if err != nil {
		log.Fatalf("startup: %v", err)
	}
	if lockFile == nil {
		if err := notifyRunningInstance(!startVisible); err != nil {
			log.Printf("Keep Awake Frame is already running (could not reach it: %v)", err)
		} else {
			log.Printf("Keep Awake Frame is already running; sent it a %s request", map[bool]string{true: "show", false: "hide"}[startVisible])
		}
		return
	}
	defer lockFile.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pwrRead := power.NewReader()
	defer pwrRead.Close()

	app := &App{
		cfg:      config.Load(),
		pwrRead:  pwrRead,
		pwr:      pwrRead.Read(),
		lock:     inhibit.NewGroup(inhibit.NewDBusLocks(backends, *sessionBus)),
		backends: backends,
		cancel:   cancel,
	}
	defer app.lock.Close()
	if !app.pwr.Known {
		log.Printf("warning: UPower unavailable; Auto mode will not inhibit until power state is known")
	}
	_ = config.Save(app.cfg)

	app.mu.Lock()
	app.reconcileLocked()
	app.mu.Unlock()

	win, err := window.Start(app.windowModel(), startVisible, window.Callbacks{OnAction: app.onWindowAction})
	if err != nil {
		log.Printf("main window unavailable (%v); continuing as tray-only", err)
	}
	app.win = win
	defer app.win.Close()
	if inhibit.UsesWaylandIdle(backends) {
		app.mu.Lock()
		app.win.SetIdleInhibit(app.wantLockLocked())
		app.mu.Unlock()
	}

	t, err := tray.Start(app.snapshot(), tray.Callbacks{
		OnToggleEnabled: app.toggleEnabled,
		OnSetMode:       app.setMode,
		OnToggleAuto:    app.toggleAutostart,
		OnToggleHidden:  app.toggleStartHidden,
		OnToggleWindow:  app.toggleWindow,
		OnQuit:          cancel,
	})
	if err != nil {
		log.Printf("tray init failed: %v", err)
		if app.win == nil {
			log.Fatalf("neither a window nor a tray icon could be created")
		}
	} else {
		app.mu.Lock()
		app.trayIcon = t
		app.mu.Unlock()
		defer t.Close()
	}

	ln := app.serveControl()
	if ln != nil {
		defer ln.Close()
		defer os.Remove(socketPath())
	}

	log.Printf("started v%s: mode=%s onAC=%v powerKnown=%v inhibiting=%v methods=%s windowVisible=%v",
		version, app.cfg.Mode, app.pwr.OnAC, app.pwr.Known, app.held(), strings.Join(backends, ","), app.win.Visible())

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			app.shutdown()
			return
		case sig := <-sigCh:
			log.Printf("received signal %v, shutting down cleanly", sig)
			app.shutdown()
			return
		case <-ticker.C:
			app.tick()
			if app.sessionGone() {
				log.Printf("desktop session ended; shutting down cleanly and releasing inhibitors")
				app.shutdown()
				return
			}
		}
	}
}

// sessionGone reports whether the desktop session this instance lives in has
// ended: the Wayland compositor connection was lost, or (when running
// tray-only) the tray's session-bus connection is gone. The app then exits
// cleanly instead of lingering with a dead window and tray.
func (a *App) sessionGone() bool {
	if a.win.Lost() {
		return true
	}
	a.mu.Lock()
	t := a.trayIcon
	a.mu.Unlock()
	return a.win == nil && t != nil && t.Disconnected()
}

func (a *App) shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lock.Held() {
		log.Printf("releasing sleep inhibitors on shutdown")
	}
	a.lock.SetWanted(false, "")
	a.win.SetIdleInhibit(false)
}

func (a *App) held() bool {
	return a.lock.Held() || a.win.IdleInhibitHeld()
}

func (a *App) tick() {
	a.mu.Lock()
	defer a.mu.Unlock()
	prevPwr := a.pwr
	prevHeld := a.held()
	a.pwr = a.pwrRead.Read()
	a.reconcileLocked()
	if a.pwr != prevPwr || a.held() != prevHeld {
		a.pushUILocked()
	}
}

func (a *App) wantLockLocked() bool {
	switch a.cfg.Mode {
	case config.ModeAlways:
		return true
	case config.ModeAuto:
		return a.pwr.Known && a.pwr.OnAC
	}
	return false
}

func (a *App) reconcileLocked() {
	want := a.wantLockLocked()
	before := a.lock.Status()
	a.lock.SetWanted(want, "Keep Awake Frame")
	if inhibit.UsesWaylandIdle(a.backends) {
		a.win.SetIdleInhibit(want)
	}
	if after := a.lock.Status(); after != before && after != "" {
		log.Printf("inhibitors (want=%v mode=%s onAC=%v): %s", want, a.cfg.Mode, a.pwr.OnAC, after)
	}
}

func (a *App) toggleEnabled() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.Mode == config.ModeOff {
		a.cfg.Mode = config.ModeAuto
	} else {
		a.cfg.Mode = config.ModeOff
	}
	a.applyModeLocked()
}

func (a *App) setMode(mode string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if mode != config.ModeAuto && mode != config.ModeAlways && mode != config.ModeOff {
		return
	}
	a.cfg.Mode = mode
	a.applyModeLocked()
}

func (a *App) applyModeLocked() {
	_ = config.Save(a.cfg)
	a.pwr = a.pwrRead.Read()
	a.reconcileLocked()
	log.Printf("mode set to %s", a.cfg.Mode)
	a.pushUILocked()
}

func (a *App) toggleAutostart() {
	a.mu.Lock()
	defer a.mu.Unlock()
	want := !a.cfg.StartOnLogin
	if err := config.SetAutostartHidden(want, a.cfg.StartHidden); err != nil {
		log.Printf("autostart update failed: %v", err)
		return
	}
	a.cfg.StartOnLogin = want
	_ = config.Save(a.cfg)
	log.Printf("start on login set to %v (hidden=%v)", want, a.cfg.StartHidden)
	a.pushUILocked()
}

func (a *App) toggleStartHidden() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.StartHidden = !a.cfg.StartHidden
	_ = config.Save(a.cfg)
	if a.cfg.StartOnLogin {
		if err := config.SetAutostartHidden(true, a.cfg.StartHidden); err != nil {
			log.Printf("autostart update failed: %v", err)
		}
	}
	log.Printf("start hidden in tray set to %v", a.cfg.StartHidden)
	a.pushUILocked()
}

func (a *App) toggleWindow() {
	if a.win == nil {
		a.toggleEnabled()
		return
	}
	a.win.Toggle()
	// Give the window goroutine a moment to apply the change before refreshing labels.
	time.Sleep(50 * time.Millisecond)
	a.pushUI()
}

func (a *App) onWindowAction(act window.Action) {
	switch act {
	case window.ActionModeAuto:
		a.setMode(config.ModeAuto)
	case window.ActionModeAlways:
		a.setMode(config.ModeAlways)
	case window.ActionModeOff:
		a.setMode(config.ModeOff)
	case window.ActionToggleAutostart:
		a.toggleAutostart()
	case window.ActionToggleStartHidden:
		a.toggleStartHidden()
	case window.ActionHide:
		a.win.Hide()
		a.pushUI()
	case window.ActionQuit:
		a.cancel()
	}
}

func (a *App) pushUI() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pushUILocked()
}

func (a *App) pushUILocked() {
	if a.trayIcon != nil {
		a.trayIcon.Update(a.snapshotLocked())
	}
	a.win.Update(a.windowModelLocked())
}

func (a *App) snapshot() tray.Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked()
}

func (a *App) snapshotLocked() tray.Snapshot {
	st := icons.StateDisabled
	if a.cfg.Mode != config.ModeOff {
		if a.held() {
			st = icons.StateActiveAC
		} else {
			st = icons.StateOnBattery
		}
	}
	return tray.Snapshot{
		State:           st,
		Mode:            a.cfg.Mode,
		OnAC:            a.pwr.OnAC,
		PowerKnown:      a.pwr.Known,
		Inhibiting:      a.held(),
		BatteryCapacity: a.pwr.BatteryCapacity,
		BatteryStatus:   a.pwr.BatteryStatus,
		StartOnLogin:    a.cfg.StartOnLogin,
		StartHidden:     a.cfg.StartHidden,
		WindowVisible:   a.win.Visible(),
	}
}

func (a *App) windowModel() window.Model {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.windowModelLocked()
}

func (a *App) windowModelLocked() window.Model {
	m := window.Model{
		Mode:         a.cfg.Mode,
		StartOnLogin: a.cfg.StartOnLogin,
		StartHidden:  a.cfg.StartHidden,
		Backends:     strings.Join(a.backends, ", "),
	}
	held := a.held()
	switch {
	case a.cfg.Mode == config.ModeOff:
		m.Headline, m.Detail, m.Tone = "Off", "SteamOS sleeps normally.", window.ToneOff
	case held && a.cfg.Mode == config.ModeAlways:
		m.Headline, m.Detail, m.Tone = "Keeping the headset awake", "Always on: sleep is blocked on AC and battery.", window.ToneActive
	case held:
		m.Headline, m.Detail, m.Tone = "Keeping the headset awake", "Auto: on AC power, sleep is blocked.", window.ToneActive
	case !a.pwr.Known:
		m.Headline, m.Detail, m.Tone = "Not blocking sleep", "Auto: power state unknown, so sleep is not blocked.", window.TonePaused
	case a.cfg.Mode == config.ModeAuto && !a.pwr.OnAC:
		m.Headline, m.Detail, m.Tone = "Paused (on battery)", "Auto: SteamOS sleeps normally while on battery.", window.TonePaused
	default:
		m.Headline, m.Detail, m.Tone = "Not blocking sleep", "The sleep inhibitor could not be acquired.", window.TonePaused
	}

	switch {
	case !a.pwr.Known:
		m.Power = "Unknown (UPower unavailable)"
	case a.pwr.OnAC:
		m.Power = "Plugged in (AC)"
	default:
		m.Power = "On battery"
	}
	if a.pwr.BatteryCapacity >= 0 {
		m.Power += fmt.Sprintf(" · battery %d%%", a.pwr.BatteryCapacity)
		if a.pwr.BatteryStatus != "" {
			m.Power += " (" + a.pwr.BatteryStatus + ")"
		}
	}

	st := a.lock.Status()
	if inhibit.UsesWaylandIdle(a.backends) {
		wl := "wayland-idle: released"
		if a.win.IdleInhibitHeld() {
			wl = "wayland-idle: held (only while window is visible)"
		}
		if st != "" {
			st += "; "
		}
		st += wl
	}
	if st == "" {
		st = "none"
	}
	if !a.wantLockLocked() {
		st = "not requested"
	}
	m.Inhibit = st
	return m
}
