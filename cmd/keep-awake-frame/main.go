package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/branpurn/keep-awake-frame/internal/backlight"
	"github.com/branpurn/keep-awake-frame/internal/config"
	"github.com/branpurn/keep-awake-frame/internal/icons"
	"github.com/branpurn/keep-awake-frame/internal/inhibit"
	"github.com/branpurn/keep-awake-frame/internal/input"
	"github.com/branpurn/keep-awake-frame/internal/power"
	"github.com/branpurn/keep-awake-frame/internal/tray"
)

type App struct {
	mu           sync.Mutex
	cfg          config.Config
	pwr          power.Status
	bl           *backlight.Controller
	lock         *inhibit.SleepLock
	trayIcon     *tray.Tray
	lastActivity time.Time
	cancel       context.CancelFunc
}

func acquireSingleInstanceLock() (*os.File, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	lockPath := filepath.Join(dir, fmt.Sprintf("keep-awake-frame-%d.lock", os.Getuid()))
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("Keep Awake Frame is already running")
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return f, nil
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[keep-awake-frame] ")

	lockFile, err := acquireSingleInstanceLock()
	if err != nil {
		log.Fatalf("startup: %v", err)
	}
	defer lockFile.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := config.Load()
	bl := backlight.New()
	if bl.Available() {
		log.Printf("backlight ready: %s (current=%d, max=%d)", bl.DeviceName(), bl.CurrentBrightness(), bl.MaxBrightness())
	} else {
		log.Printf("warning: no writable /sys/class/backlight device found")
	}

	sleepLock, err := inhibit.New()
	if err != nil {
		log.Fatalf("inhibit init failed: %v", err)
	}
	defer sleepLock.Close()

	app := &App{
		cfg:          cfg,
		pwr:          power.Read(),
		bl:           bl,
		lock:         sleepLock,
		lastActivity: time.Now(),
		cancel:       cancel,
	}

	app.reconcileLocked()

	t, err := tray.Start(app.snapshotLocked(), tray.Callbacks{
		OnToggleEnabled: app.toggleEnabled,
		OnBlankOrWake:   app.toggleBlank,
		OnSetTimeout:    app.setTimeout,
		OnToggleAuto:    app.toggleAutostart,
		OnQuit:          cancel,
	})
	if err != nil {
		log.Fatalf("tray init failed: %v", err)
	}
	app.mu.Lock()
	app.trayIcon = t
	app.mu.Unlock()
	defer t.Close()

	log.Printf("started: enabled=%v onAC=%v inhibiting=%v idleTimeout=%dm",
		app.cfg.Enabled, app.pwr.OnAC, app.lock.Held(), app.cfg.IdleTimeoutMinutes)

	inp := input.NewMonitor()
	inp.Start(ctx)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	powerTicker := time.NewTicker(2 * time.Second)
	defer powerTicker.Stop()

	guardTicker := time.NewTicker(200 * time.Millisecond)
	defer guardTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			app.shutdown()
			return
		case sig := <-sigCh:
			log.Printf("received signal %v, shutting down cleanly", sig)
			app.shutdown()
			return
		case ev := <-inp.Events():
			app.handleInput(ev)
		case <-guardTicker.C:
			app.bl.EnforceBlank()
		case <-powerTicker.C:
			app.tick()
		}
	}
}

func (a *App) shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bl.IsBlanked() {
		log.Printf("restoring panels on shutdown")
		_ = a.bl.Wake()
	}
	if a.lock.Held() {
		log.Printf("releasing sleep inhibitor on shutdown")
		a.lock.Release()
	}
}

func (a *App) handleInput(ev input.EventKind) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.bl.IsBlanked() {
		// ONLY intentional keyboard key or controller button wakes blanked panels.
		// Pointer movement, scroll, and mouse clicks are ignored while blanked.
		if ev == input.EventWakeKey {
			log.Printf("intentional key/controller press detected: waking HMD panels")
			_ = a.bl.Wake()
			a.lastActivity = time.Now()
			a.pushTrayLocked()
		}
		return
	}

	// While unblanked (active use), any input resets the idle timer so panels never blank mid-use.
	a.lastActivity = time.Now()
}

func (a *App) tick() {
	a.mu.Lock()
	defer a.mu.Unlock()

	prevPwr := a.pwr
	prevBlank := a.bl.IsBlanked()
	prevHeld := a.lock.Held()
	prevCurB := a.bl.CurrentBrightness()

	a.pwr = power.Read()
	a.bl.ObserveUnblanked()

	// Check AC transitions and sleep lock
	a.reconcileLocked()

	// Check idle panel blanking (only while enabled & on AC & unblanked & timeout > 0)
	if a.cfg.Enabled && a.pwr.OnAC && !a.bl.IsBlanked() && a.cfg.IdleTimeoutMinutes > 0 {
		idleFor := time.Since(a.lastActivity)
		if idleFor >= time.Duration(a.cfg.IdleTimeoutMinutes)*time.Minute {
			log.Printf("idle for %v on AC: blanking HMD panels", idleFor.Round(time.Second))
			if err := a.bl.Blank(); err != nil {
				log.Printf("blank failed: %v", err)
			}
		}
	}

	if a.pwr != prevPwr || a.bl.IsBlanked() != prevBlank || a.lock.Held() != prevHeld || a.bl.CurrentBrightness() != prevCurB {
		a.pushTrayLocked()
	}
}

func (a *App) reconcileLocked() {
	wantLock := a.cfg.Enabled && a.pwr.OnAC
	if wantLock && !a.lock.Held() {
		if err := a.lock.Acquire("AC keep-awake active"); err != nil {
			log.Printf("failed to acquire sleep lock: %v", err)
		} else {
			log.Printf("AC connected: sleep inhibitor acquired")
		}
	} else if !wantLock && a.lock.Held() {
		a.lock.Release()
		log.Printf("sleep inhibitor released (enabled=%v onAC=%v)", a.cfg.Enabled, a.pwr.OnAC)
		// If unplugged while blanked, stop enforcing blank so SteamOS can sleep cleanly
		if !a.pwr.OnAC && a.bl.IsBlanked() {
			a.bl.ReleaseBlankWithoutRestore()
		}
	}
}

func (a *App) toggleEnabled() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg.Enabled = !a.cfg.Enabled
	_ = config.Save(a.cfg)
	if !a.cfg.Enabled && a.bl.IsBlanked() {
		_ = a.bl.Wake()
	}
	a.lastActivity = time.Now()
	a.reconcileLocked()
	log.Printf("toggled enabled=%v", a.cfg.Enabled)
	a.pushTrayLocked()
}

func (a *App) toggleBlank() {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.bl.IsBlanked() {
		log.Printf("manual wake requested from tray")
		_ = a.bl.Wake()
		a.lastActivity = time.Now()
	} else {
		log.Printf("manual panel blank requested from tray")
		if err := a.bl.Blank(); err != nil {
			log.Printf("blank failed: %v", err)
		}
	}
	a.pushTrayLocked()
}

func (a *App) setTimeout(minutes int) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg.IdleTimeoutMinutes = minutes
	a.lastActivity = time.Now()
	_ = config.Save(a.cfg)
	log.Printf("idle timeout set to %d min", minutes)
	a.pushTrayLocked()
}

func (a *App) toggleAutostart() {
	a.mu.Lock()
	defer a.mu.Unlock()

	want := !a.cfg.StartOnLogin
	if err := config.SetAutostart(want); err != nil {
		log.Printf("autostart update failed: %v", err)
		return
	}
	a.cfg.StartOnLogin = want
	_ = config.Save(a.cfg)
	log.Printf("start on login set to %v", want)
	a.pushTrayLocked()
}

func (a *App) snapshotLocked() tray.Snapshot {
	st := icons.StateDisabled
	if a.cfg.Enabled {
		if !a.pwr.OnAC {
			st = icons.StateOnBattery
		} else if a.bl.IsBlanked() {
			st = icons.StatePanelsBlanked
		} else {
			st = icons.StateActiveAC
		}
	}

	return tray.Snapshot{
		State:              st,
		Enabled:            a.cfg.Enabled,
		OnAC:               a.pwr.OnAC,
		PanelsBlanked:      a.bl.IsBlanked(),
		Inhibiting:         a.lock.Held(),
		BatteryCapacity:    a.pwr.BatteryCapacity,
		BatteryStatus:      a.pwr.BatteryStatus,
		CurrentBrightness:  a.bl.CurrentBrightness(),
		MaxBrightness:      a.bl.MaxBrightness(),
		IdleTimeoutMinutes: a.cfg.IdleTimeoutMinutes,
		StartOnLogin:       a.cfg.StartOnLogin,
	}
}

func (a *App) pushTrayLocked() {
	if a.trayIcon != nil {
		a.trayIcon.Update(a.snapshotLocked())
	}
}
