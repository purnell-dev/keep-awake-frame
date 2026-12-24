package window

import (
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
)

// Callbacks are invoked (on their own goroutine) when the user activates a
// control in the window.
type Callbacks struct {
	OnAction func(Action)
	// OnClosed is called when the windowing connection is lost.
	OnClosed func()
}

// Window is a handle to the main window. All methods are safe from any goroutine.
type Window struct {
	impl backend

	mu      sync.Mutex
	model   Model
	visible bool
	closed  bool
	lost    bool // display server connection ended on its own
}

type command struct {
	kind    cmdKind
	visible bool
}

type cmdKind int

const (
	cmdSetVisible cmdKind = iota
	cmdRedraw
	cmdIdleInhibit
	cmdQuit
)

type backend interface {
	post(command)
	idleHeld() bool
	close()
}

// Available reports whether a graphical display (Wayland or X11) is reachable.
func Available() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

// Start connects to the display server and starts the window event loop in the
// background. If show is false the window starts hidden (tray only) but can be
// shown later with Show.
func Start(initial Model, show bool, cb Callbacks) (*Window, error) {
	r, err := newRenderer()
	if err != nil {
		return nil, fmt.Errorf("load fonts: %w", err)
	}
	w := &Window{model: initial, visible: show}
	var errs []error
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		b, err := startWayland(w, r, cb)
		if err == nil {
			w.impl = b
			return w, nil
		}
		errs = append(errs, fmt.Errorf("wayland: %w", err))
	}
	if os.Getenv("DISPLAY") != "" {
		b, err := startX11(w, r, cb)
		if err == nil {
			w.impl = b
			return w, nil
		}
		errs = append(errs, fmt.Errorf("x11: %w", err))
	}
	if len(errs) == 0 {
		return nil, errors.New("no WAYLAND_DISPLAY or DISPLAY in environment")
	}
	return nil, errors.Join(errs...)
}

func (w *Window) snapshot() (Model, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.model, w.visible
}

// Update replaces the displayed model and redraws if visible.
func (w *Window) Update(m Model) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.model = m
	w.mu.Unlock()
	w.impl.post(command{kind: cmdRedraw})
}

func (w *Window) setVisible(v bool) {
	w.mu.Lock()
	w.visible = v
	w.mu.Unlock()
	w.impl.post(command{kind: cmdSetVisible, visible: v})
}

// Show maps the window.
func (w *Window) Show() {
	if w != nil {
		w.setVisible(true)
	}
}

// Hide unmaps the window (the app keeps running in the tray).
func (w *Window) Hide() {
	if w != nil {
		w.setVisible(false)
	}
}

// Toggle shows the window if hidden and hides it if visible.
func (w *Window) Toggle() {
	if w == nil {
		return
	}
	w.mu.Lock()
	v := !w.visible
	w.visible = v
	w.mu.Unlock()
	w.impl.post(command{kind: cmdSetVisible, visible: v})
}

// Visible reports whether the window is currently mapped.
func (w *Window) Visible() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.visible
}

// SetIdleInhibit turns the Wayland idle-inhibit-unstable-v1 inhibitor on the
// window surface on or off. It only has an effect on Wayland, and compositors
// only honour it while the window is visible.
func (w *Window) SetIdleInhibit(on bool) {
	if w == nil {
		return
	}
	w.impl.post(command{kind: cmdIdleInhibit, visible: on})
}

// IdleInhibitHeld reports whether a Wayland idle inhibitor object exists.
func (w *Window) IdleInhibitHeld() bool {
	if w == nil {
		return false
	}
	return w.impl.idleHeld()
}

// markLost records that the display server connection ended unexpectedly.
func (w *Window) markLost() {
	w.mu.Lock()
	w.lost = true
	w.mu.Unlock()
}

// Lost reports whether the display server (Wayland compositor or X server)
// went away while the app was running, e.g. when the nested desktop shuts
// down. A nil *Window (no window could be created) is not "lost".
func (w *Window) Lost() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lost
}

// Close destroys the window and ends its event loop.
func (w *Window) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	w.mu.Unlock()
	w.impl.close()
}

func fire(cb Callbacks, a Action) {
	if cb.OnAction != nil && a != ActionNone {
		go cb.OnAction(a)
	}
}

func logWindow(format string, args ...any) {
	log.Printf("window: "+format, args...)
}

// rgbaToBGRA converts Go RGBA pixels into the little-endian ARGB8888 /
// X11 ZPixmap byte order (B, G, R, X) in place on a copy.
func rgbaToBGRA(src []byte) []byte {
	dst := make([]byte, len(src))
	for i := 0; i+3 < len(src); i += 4 {
		dst[i] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i]
		dst[i+3] = 0xff
	}
	return dst
}
