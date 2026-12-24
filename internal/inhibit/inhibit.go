package inhibit

import (
	"fmt"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	portalName  = "org.freedesktop.portal.Desktop"
	portalPath  = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	inhibitFlag = uint32(4) // Suspend only (8 = Idle is deliberately NOT requested)
)

// SleepLock holds a sandboxed org.freedesktop.portal.Inhibit request with the
// Suspend flag (4) only. The portal ties the request to this D-Bus connection,
// so closing the request (or process exit) releases it.
type SleepLock struct {
	mu     sync.Mutex
	conn   *dbus.Conn
	handle dbus.ObjectPath
	held   bool
}

func New() (*SleepLock, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connect session bus: %w", err)
	}
	return &SleepLock{conn: conn}, nil
}

func (l *SleepLock) Acquire(reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		return nil
	}
	if l.conn == nil || !l.conn.Connected() {
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return fmt.Errorf("reconnect session bus: %w", err)
		}
		l.conn = conn
	}
	var handle dbus.ObjectPath
	err := l.conn.Object(portalName, portalPath).Call(
		"org.freedesktop.portal.Inhibit.Inhibit",
		0,
		"",
		inhibitFlag,
		map[string]dbus.Variant{"reason": dbus.MakeVariant(reason)},
	).Store(&handle)
	if err != nil {
		return fmt.Errorf("portal Inhibit: %w", err)
	}
	l.handle = handle
	l.held = true
	return nil
}

func (l *SleepLock) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.held {
		return
	}
	if l.conn != nil && l.handle != "" {
		_ = l.conn.Object(portalName, l.handle).Call("org.freedesktop.portal.Request.Close", 0).Err
	}
	l.handle = ""
	l.held = false
}

func (l *SleepLock) Held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

// Handle returns the portal request object path of the active inhibition.
func (l *SleepLock) Handle() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.handle)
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
