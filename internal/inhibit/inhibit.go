package inhibit

import (
	"fmt"
	"sync"
	"syscall"

	"github.com/godbus/dbus/v5"
)

// SleepLock holds a systemd-logind "sleep" block inhibitor FD.
// Closing the FD (or process exit) automatically releases the lock.
type SleepLock struct {
	mu   sync.Mutex
	conn *dbus.Conn
	fd   int
	held bool
}

func New() (*SleepLock, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("connect system bus: %w", err)
	}
	return &SleepLock{conn: conn, fd: -1}, nil
}

func (l *SleepLock) Acquire(reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		return nil
	}
	obj := l.conn.Object("org.freedesktop.login1", "/org/freedesktop/login1")
	var ufd dbus.UnixFD
	err := obj.Call(
		"org.freedesktop.login1.Manager.Inhibit",
		0,
		"sleep",
		"Keep Awake Frame",
		reason,
		"block",
	).Store(&ufd)
	if err != nil {
		return fmt.Errorf("login1 Inhibit: %w", err)
	}
	l.fd = int(ufd)
	l.held = true
	return nil
}

func (l *SleepLock) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.held {
		return
	}
	if l.fd >= 0 {
		_ = syscall.Close(l.fd)
		l.fd = -1
	}
	l.held = false
}

func (l *SleepLock) Held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

func (l *SleepLock) Close() {
	l.Release()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil {
		_ = l.conn.Close()
		l.conn = nil
	}
}
