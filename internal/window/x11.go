package window

import (
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

type x11Backend struct {
	w  *Window
	r  *renderer
	cb Callbacks

	mu     sync.Mutex
	cmds   []command
	closed bool

	X        *xgb.Conn
	screen   *xproto.ScreenInfo
	win      xproto.Window
	gc       xproto.Gcontext
	mapped   bool
	hover    Action
	wmDelete xproto.Atom
}

func startX11(w *Window, r *renderer, cb Callbacks) (*x11Backend, error) {
	X, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	b := &x11Backend{w: w, r: r, cb: cb, X: X}
	b.screen = xproto.Setup(X).DefaultScreen(X)

	wid, err := X.NewId()
	if err != nil {
		X.Close()
		return nil, err
	}
	b.win = xproto.Window(wid)
	mask := uint32(xproto.CwBackPixel | xproto.CwEventMask)
	vals := []uint32{0x00fcfcfc, xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskPointerMotion | xproto.EventMaskLeaveWindow | xproto.EventMaskStructureNotify}
	if err := xproto.CreateWindowChecked(X, b.screen.RootDepth, b.win, b.screen.Root,
		0, 0, Width, Height, 0, xproto.WindowClassInputOutput, b.screen.RootVisual, mask, vals).Check(); err != nil {
		X.Close()
		return nil, err
	}
	gid, err := X.NewId()
	if err != nil {
		X.Close()
		return nil, err
	}
	b.gc = xproto.Gcontext(gid)
	xproto.CreateGC(X, b.gc, xproto.Drawable(b.win), 0, nil)

	xproto.ChangeProperty(X, xproto.PropModeReplace, b.win, xproto.AtomWmName, xproto.AtomString, 8, uint32(len("Keep Awake Frame")), []byte("Keep Awake Frame"))
	class := "keep-awake-frame\x00Keep-awake-frame\x00"
	xproto.ChangeProperty(X, xproto.PropModeReplace, b.win, xproto.AtomWmClass, xproto.AtomString, 8, uint32(len(class)), []byte(class))

	if a, err := xproto.InternAtom(X, false, uint16(len("WM_PROTOCOLS")), "WM_PROTOCOLS").Reply(); err == nil && a != nil {
		if d, err := xproto.InternAtom(X, false, uint16(len("WM_DELETE_WINDOW")), "WM_DELETE_WINDOW").Reply(); err == nil && d != nil {
			b.wmDelete = d.Atom
			buf := make([]byte, 4)
			xgb.Put32(buf, uint32(d.Atom))
			xproto.ChangeProperty(X, xproto.PropModeReplace, b.win, a.Atom, xproto.AtomAtom, 32, 1, buf)
		}
	}
	// Fixed size.
	hints := make([]byte, 18*4)
	xgb.Put32(hints[0:], 1<<4|1<<5) // PMinSize | PMaxSize
	xgb.Put32(hints[5*4:], Width)
	xgb.Put32(hints[6*4:], Height)
	xgb.Put32(hints[7*4:], Width)
	xgb.Put32(hints[8*4:], Height)
	xproto.ChangeProperty(X, xproto.PropModeReplace, b.win, xproto.AtomWmNormalHints, xproto.AtomWmSizeHints, 32, 18, hints)

	_, show := w.snapshot()
	if show {
		xproto.MapWindow(X, b.win)
		b.mapped = true
	}
	go b.loop()
	return b, nil
}

func (b *x11Backend) post(c command) {
	b.mu.Lock()
	if !b.closed {
		b.cmds = append(b.cmds, c)
	}
	b.mu.Unlock()
}

func (b *x11Backend) idleHeld() bool { return false }

func (b *x11Backend) close() { b.post(command{kind: cmdQuit}) }

func (b *x11Backend) loop() {
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		for {
			ev, xerr := b.X.PollForEvent()
			if ev == nil && xerr == nil {
				break
			}
			if xerr != nil {
				logWindow("x11 error: %v", xerr)
				continue
			}
			b.handle(ev)
		}
		quit := b.processCommands()
		if quit {
			break
		}
		select {
		case <-tick.C:
		}
	}
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.X.Close()
	if b.cb.OnClosed != nil {
		go b.cb.OnClosed()
	}
}

func (b *x11Backend) processCommands() bool {
	b.mu.Lock()
	cmds := b.cmds
	b.cmds = nil
	b.mu.Unlock()
	for _, c := range cmds {
		switch c.kind {
		case cmdSetVisible:
			if c.visible && !b.mapped {
				xproto.MapWindow(b.X, b.win)
				b.mapped = true
			} else if !c.visible && b.mapped {
				xproto.UnmapWindow(b.X, b.win)
				b.mapped = false
			}
		case cmdRedraw:
			if b.mapped {
				b.draw()
			}
		case cmdIdleInhibit:
			if c.visible {
				logWindow("wayland-idle requested but the window is running on X11; ignored")
			}
		case cmdQuit:
			return true
		}
	}
	return false
}

func (b *x11Backend) handle(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.ExposeEvent:
		if b.mapped {
			b.draw()
		}
	case xproto.MotionNotifyEvent:
		m, _ := b.w.snapshot()
		h := hitTest(m, int(e.EventX), int(e.EventY))
		if h != b.hover {
			b.hover = h
			b.draw()
		}
	case xproto.LeaveNotifyEvent:
		if b.hover != ActionNone {
			b.hover = ActionNone
			b.draw()
		}
	case xproto.ButtonPressEvent:
		if e.Detail == 1 {
			m, _ := b.w.snapshot()
			fire(b.cb, hitTest(m, int(e.EventX), int(e.EventY)))
		}
	case xproto.ClientMessageEvent:
		if b.wmDelete != 0 && len(e.Data.Data32) > 0 && xproto.Atom(e.Data.Data32[0]) == b.wmDelete {
			b.w.mu.Lock()
			b.w.visible = false
			b.w.mu.Unlock()
			xproto.UnmapWindow(b.X, b.win)
			b.mapped = false
		}
	}
}

func (b *x11Backend) draw() {
	m, _ := b.w.snapshot()
	img := b.r.Render(m, b.hover)
	data := rgbaToBGRA(img.Pix)
	// PutImage requests must stay under the X server's maximum request size,
	// so send the image in horizontal strips.
	maxBytes := int(xproto.Setup(b.X).MaximumRequestLength)*4 - 64
	rows := maxBytes / (Width * 4)
	if rows < 1 {
		rows = 1
	}
	for y := 0; y < Height; y += rows {
		h := rows
		if y+h > Height {
			h = Height - y
		}
		strip := data[y*Width*4 : (y+h)*Width*4]
		xproto.PutImage(b.X, xproto.ImageFormatZPixmap, xproto.Drawable(b.win), b.gc,
			Width, uint16(h), 0, int16(y), 0, b.screen.RootDepth, strip)
	}
}
