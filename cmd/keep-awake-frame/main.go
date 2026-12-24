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

	"github.com/branpurn/keep-awake-frame/internal/config"
	"github.com/branpurn/keep-awake-frame/internal/icons"
	"github.com/branpurn/keep-awake-frame/internal/inhibit"
	"github.com/branpurn/keep-awake-frame/internal/power"
	"github.com/branpurn/keep-awake-frame/internal/tray"
)

type App struct {
	mu       sync.Mutex
	cfg      config.Config
	pwr      power.Status
	pwrRead  *power.Reader
	lock     *inhibit.SleepLock
	trayIcon *tray.Tray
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

	sleepLock, err := inhibit.New()
	if err != nil {
		log.Fatalf("inhibit init failed: %v", err)
	}
	defer sleepLock.Close()

	pwrRead := power.NewReader()
	defer pwrRead.Close()

	app := &App{
		cfg:     config.Load(),
		pwrRead: pwrRead,
		pwr:     pwrRead.Read(),
		lock:    sleepLock,
	}
	if !app.pwr.Known {
		log.Printf("warning: UPower unavailable; Auto mode will not inhibit until power state is known")
	}
	_ = config.Save(app.cfg) // persist migrated config

	app.mu.Lock()
	app.reconcileLocked()
	app.mu.Unlock()

	t, err := tray.Start(app.snapshot(), tray.Callbacks{
		OnToggleEnabled: app.toggleEnabled,
		OnSetMode:       app.setMode,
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

	log.Printf("started (portal-only v2): mode=%s onAC=%v powerKnown=%v inhibiting=%v", app.cfg.Mode, app.pwr.OnAC, app.pwr.Known, app.lock.Held())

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
		}
	}
}

func (a *App) shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lock.Held() {
		log.Printf("releasing portal sleep inhibitor on shutdown")
		a.lock.Release()
	}
}

func (a *App) tick() {
	a.mu.Lock()
	defer a.mu.Unlock()
	prevPwr := a.pwr
	prevHeld := a.lock.Held()
	a.pwr = a.pwrRead.Read()
	a.reconcileLocked()
	if a.pwr != prevPwr || a.lock.Held() != prevHeld {
		a.pushTrayLocked()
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
	if want && !a.lock.Held() {
		if err := a.lock.Acquire("Keep Awake Frame"); err != nil {
			log.Printf("failed to acquire portal sleep inhibitor: %v", err)
		} else {
			log.Printf("portal sleep inhibitor acquired (suspend only) mode=%s onAC=%v handle=%s", a.cfg.Mode, a.pwr.OnAC, a.lock.Handle())
		}
	} else if !want && a.lock.Held() {
		a.lock.Release()
		log.Printf("portal sleep inhibitor released (mode=%s onAC=%v known=%v)", a.cfg.Mode, a.pwr.OnAC, a.pwr.Known)
	}
}

// toggleEnabled flips between Off and Auto (left-click).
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

func (a *App) snapshot() tray.Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked()
}

func (a *App) snapshotLocked() tray.Snapshot {
	st := icons.StateDisabled
	if a.cfg.Mode != config.ModeOff {
		if a.lock.Held() {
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
		Inhibiting:      a.lock.Held(),
		BatteryCapacity: a.pwr.BatteryCapacity,
		BatteryStatus:   a.pwr.BatteryStatus,
		StartOnLogin:    a.cfg.StartOnLogin,
	}
}

func (a *App) pushTrayLocked() {
	if a.trayIcon != nil {
		a.trayIcon.Update(a.snapshotLocked())
	}
}
