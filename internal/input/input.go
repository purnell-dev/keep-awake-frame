package input

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	evKey = 0x01
	evRel = 0x02

	keyPower   = 116
	keySleep   = 142
	keySuspend = 205
)

type EventKind int

const (
	EventActivity EventKind = iota // Pointer movement, scroll, or clicks (resets idle timer when unblanked; NEVER wakes blanked panels)
	EventWakeKey                   // Keyboard key press or controller button press (wakes blanked panels AND resets idle timer)
)

type Monitor struct {
	events  chan EventKind
	mu      sync.Mutex
	watched map[string]struct{}
}

func NewMonitor() *Monitor {
	return &Monitor{
		events:  make(chan EventKind, 64),
		watched: make(map[string]struct{}),
	}
}

func (m *Monitor) Events() <-chan EventKind {
	return m.events
}

func (m *Monitor) Start(ctx context.Context) {
	m.scan(ctx)
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.scan(ctx)
			}
		}
	}()
}

func (m *Monitor) scan(ctx context.Context) {
	matches, err := filepath.Glob("/dev/input/event*")
	if err != nil {
		return
	}
	for _, path := range matches {
		m.mu.Lock()
		_, already := m.watched[path]
		if !already {
			m.watched[path] = struct{}{}
		}
		m.mu.Unlock()
		if !already {
			go m.watchDevice(ctx, path)
		}
	}
}

func (m *Monitor) watchDevice(ctx context.Context, path string) {
	defer func() {
		m.mu.Lock()
		delete(m.watched, path)
		m.mu.Unlock()
	}()

	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	go func() {
		<-ctx.Done()
		_ = f.Close()
	}()

	// 64-bit Linux struct input_event: int64 tv_sec, int64 tv_usec, uint16 type, uint16 code, int32 value (24 bytes)
	buf := make([]byte, 24)
	for {
		if _, err := io.ReadFull(f, buf); err != nil {
			return
		}
		evType := binary.LittleEndian.Uint16(buf[16:18])
		code := binary.LittleEndian.Uint16(buf[18:20])
		val := int32(binary.LittleEndian.Uint32(buf[20:24]))

		if evType == evKey && val == 1 {
			if isIntentionalWakeButton(code) {
				m.emit(EventWakeKey)
			} else if isMouseButton(code) {
				m.emit(EventActivity)
			}
		} else if evType == evRel {
			m.emit(EventActivity)
		}
	}
}

func (m *Monitor) emit(kind EventKind) {
	select {
	case m.events <- kind:
	default:
	}
}

// isIntentionalWakeButton returns true ONLY for keyboard keys and gamepad/controller buttons.
// Pointer buttons, touch events, and power/sleep keys are excluded.
func isIntentionalWakeButton(code uint16) bool {
	if code == keyPower || code == keySleep || code == keySuspend {
		return false
	}
	// Standard keyboard keys (KEY_ESC=1 .. KEY_MAX_STD=248)
	if code >= 1 && code <= 248 {
		return true
	}
	// Joystick / Gamepad buttons (BTN_JOYSTICK 0x120 .. BTN_THUMBR 0x13e)
	if code >= 0x120 && code <= 0x13e {
		return true
	}
	// D-Pad buttons (BTN_DPAD_UP 0x220 .. BTN_DPAD_RIGHT 0x223)
	if code >= 0x220 && code <= 0x223 {
		return true
	}
	return false
}

func isMouseButton(code uint16) bool {
	// BTN_MOUSE 0x110 .. BTN_TASK 0x117, BTN_TOUCH 0x14a
	return (code >= 0x110 && code <= 0x117) || code == 0x14a
}
