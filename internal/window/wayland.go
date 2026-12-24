package window

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"

	"github.com/rajveermalviya/go-wayland/wayland/client"
	xdg_shell "github.com/rajveermalviya/go-wayland/wayland/stable/xdg-shell"
	idleinhibit "github.com/rajveermalviya/go-wayland/wayland/unstable/idle-inhibit-v1"
	xdgdecor "github.com/rajveermalviya/go-wayland/wayland/unstable/xdg-decoration-v1"
	"golang.org/x/sys/unix"
)

type wlBackend struct {
	w  *Window
	r  *renderer
	cb Callbacks

	mu     sync.Mutex // serializes writes to the Wayland socket
	cmds   []command
	quit   chan struct{}
	closed bool

	display    *client.Display
	registry   *client.Registry
	compositor *client.Compositor
	shm        *client.Shm
	wmBase     *xdg_shell.WmBase
	seat       *client.Seat
	pointer    *client.Pointer
	decoMgr    *xdgdecor.DecorationManager
	idleMgr    *idleinhibit.IdleInhibitManager

	surface    *client.Surface
	xdgSurface *xdg_shell.Surface
	toplevel   *xdg_shell.Toplevel
	deco       *xdgdecor.ToplevelDecoration
	idleObj    *idleinhibit.IdleInhibitor
	mapped     bool
	configured bool

	idleWanted bool
	ptrX       int
	ptrY       int
	hover      Action
}

func startWayland(w *Window, r *renderer, cb Callbacks) (*wlBackend, error) {
	b := &wlBackend{w: w, r: r, cb: cb, quit: make(chan struct{})}
	display, err := client.Connect("")
	if err != nil {
		return nil, err
	}
	b.display = display
	display.SetErrorHandler(func(e client.DisplayErrorEvent) {
		logWindow("wayland protocol error: object %d code %d: %s", e.ObjectId, e.Code, e.Message)
	})
	registry, err := display.GetRegistry()
	if err != nil {
		_ = display.Context().Close()
		return nil, err
	}
	b.registry = registry
	registry.SetGlobalHandler(b.onGlobal)
	if err := b.roundTrip(); err != nil {
		_ = display.Context().Close()
		return nil, err
	}
	if b.compositor == nil || b.shm == nil || b.wmBase == nil {
		_ = display.Context().Close()
		return nil, errors.New("compositor lacks wl_compositor, wl_shm or xdg_wm_base")
	}
	if b.seat != nil {
		b.seat.SetCapabilitiesHandler(b.onSeatCapabilities)
	}
	_, show := w.snapshot()
	if show {
		if err := b.mapWindow(); err != nil {
			_ = display.Context().Close()
			return nil, err
		}
	}
	go b.loop()
	return b, nil
}

func (b *wlBackend) post(c command) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.cmds = append(b.cmds, c)
	b.mu.Unlock()
	// Wake the dispatch loop by causing the server to send an event. A sync
	// request always gets a wl_callback.done reply.
	b.mu.Lock()
	if cb, err := b.display.Sync(); err == nil {
		_ = cb
	}
	b.mu.Unlock()
}

func (b *wlBackend) idleHeld() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.idleObj != nil
}

func (b *wlBackend) close() {
	b.post(command{kind: cmdQuit})
}

func (b *wlBackend) loop() {

	for {
		ctx := b.display.Context()
		err := ctx.Dispatch()
		if err != nil {
			select {
			case <-b.quit:
			default:
				logWindow("wayland connection lost: %v", err)
				b.w.markLost()
			}
			break
		}
		if b.processCommands() {
			break
		}
	}
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.unmapWindow()
	_ = b.display.Context().Close()
	if b.cb.OnClosed != nil {
		go b.cb.OnClosed()
	}
}

// processCommands applies queued commands; returns true when quitting.
func (b *wlBackend) processCommands() bool {
	b.mu.Lock()
	cmds := b.cmds
	b.cmds = nil
	b.mu.Unlock()
	for _, c := range cmds {
		switch c.kind {
		case cmdSetVisible:
			if c.visible && !b.mapped {
				if err := b.mapWindow(); err != nil {
					logWindow("show failed: %v", err)
				}
			} else if !c.visible && b.mapped {
				b.unmapWindow()
			}
		case cmdRedraw:
			if b.mapped && b.configured {
				b.draw()
			}
		case cmdIdleInhibit:
			b.idleWanted = c.visible
			b.syncIdleInhibitor()
		case cmdQuit:
			return true
		}
	}
	return false
}

func (b *wlBackend) onGlobal(e client.RegistryGlobalEvent) {
	ctx := b.display.Context()

	switch e.Interface {
	case "wl_compositor":
		b.compositor = client.NewCompositor(ctx)
		_ = b.registry.Bind(e.Name, e.Interface, min(e.Version, 4), b.compositor)
	case "wl_shm":
		b.shm = client.NewShm(ctx)
		_ = b.registry.Bind(e.Name, e.Interface, 1, b.shm)
	case "xdg_wm_base":
		b.wmBase = xdg_shell.NewWmBase(ctx)
		_ = b.registry.Bind(e.Name, e.Interface, 1, b.wmBase)
		b.wmBase.SetPingHandler(func(p xdg_shell.WmBasePingEvent) {
			b.mu.Lock()
			_ = b.wmBase.Pong(p.Serial)
			b.mu.Unlock()
		})
	case "wl_seat":
		b.seat = client.NewSeat(ctx)
		_ = b.registry.Bind(e.Name, e.Interface, min(e.Version, 5), b.seat)
	case "zxdg_decoration_manager_v1":
		b.decoMgr = xdgdecor.NewDecorationManager(ctx)
		_ = b.registry.Bind(e.Name, e.Interface, 1, b.decoMgr)
	case "zwp_idle_inhibit_manager_v1":
		b.idleMgr = idleinhibit.NewIdleInhibitManager(ctx)
		_ = b.registry.Bind(e.Name, e.Interface, 1, b.idleMgr)
	}
}

func (b *wlBackend) onSeatCapabilities(e client.SeatCapabilitiesEvent) {
	hasPointer := e.Capabilities&uint32(client.SeatCapabilityPointer) != 0
	if hasPointer && b.pointer == nil {
		p, err := b.seat.GetPointer()
		if err != nil {
			return
		}
		b.pointer = p
		p.SetEnterHandler(func(ev client.PointerEnterEvent) {
			b.ptrX, b.ptrY = int(ev.SurfaceX), int(ev.SurfaceY)
			b.updateHover()
		})
		p.SetMotionHandler(func(ev client.PointerMotionEvent) {
			b.ptrX, b.ptrY = int(ev.SurfaceX), int(ev.SurfaceY)
			b.updateHover()
		})
		p.SetLeaveHandler(func(ev client.PointerLeaveEvent) {
			if b.hover != ActionNone {
				b.hover = ActionNone
				b.draw()
			}
		})
		p.SetButtonHandler(func(ev client.PointerButtonEvent) {
			if ev.Button != 0x110 || ev.State != uint32(client.PointerButtonStatePressed) { // BTN_LEFT
				return
			}
			m, _ := b.w.snapshot()
			fire(b.cb, hitTest(m, b.ptrX, b.ptrY))
		})
	} else if !hasPointer && b.pointer != nil {
		_ = b.pointer.Release()
		b.pointer = nil
	}
}

func (b *wlBackend) updateHover() {
	m, _ := b.w.snapshot()
	h := hitTest(m, b.ptrX, b.ptrY)
	if h != b.hover {
		b.hover = h
		if b.mapped && b.configured {
			b.draw()
		}
	}
}

func (b *wlBackend) mapWindow() error {

	surface, err := b.compositor.CreateSurface()
	if err != nil {
		return err
	}
	xs, err := b.wmBase.GetXdgSurface(surface)
	if err != nil {
		return err
	}
	tl, err := xs.GetToplevel()
	if err != nil {
		return err
	}
	b.surface, b.xdgSurface, b.toplevel = surface, xs, tl
	b.configured = false
	xs.SetConfigureHandler(func(e xdg_shell.SurfaceConfigureEvent) {
		b.mu.Lock()
		_ = xs.AckConfigure(e.Serial)
		b.mu.Unlock()
		b.configured = true
		b.draw()
	})
	tl.SetCloseHandler(func(xdg_shell.ToplevelCloseEvent) {
		// Closing the window hides it to the tray; Quit is a separate button.
		b.w.mu.Lock()
		b.w.visible = false
		b.w.mu.Unlock()
		b.unmapWindow()
	})
	_ = tl.SetTitle("Keep Awake Frame — for Linux-based HMDs")
	_ = tl.SetAppId("keep-awake-frame")
	_ = tl.SetMinSize(Width, Height)
	_ = tl.SetMaxSize(Width, Height)
	if b.decoMgr != nil {
		if d, err := b.decoMgr.GetToplevelDecoration(tl); err == nil {
			b.deco = d
			_ = d.SetMode(uint32(xdgdecor.ToplevelDecorationModeServerSide))
		}
	}
	b.mapped = true
	b.syncIdleInhibitor()
	// Initial commit without a buffer triggers the first configure.
	return surface.Commit()
}

func (b *wlBackend) unmapWindow() {
	if !b.mapped {
		return
	}
	if b.idleObj != nil {
		_ = b.idleObj.Destroy()
		b.idleObj = nil
	}
	if b.deco != nil {
		_ = b.deco.Destroy()
		b.deco = nil
	}
	if b.toplevel != nil {
		_ = b.toplevel.Destroy()
	}
	if b.xdgSurface != nil {
		_ = b.xdgSurface.Destroy()
	}
	if b.surface != nil {
		_ = b.surface.Destroy()
	}
	b.toplevel, b.xdgSurface, b.surface = nil, nil, nil
	b.mapped = false
	b.configured = false
	b.hover = ActionNone
}

func (b *wlBackend) syncIdleInhibitor() {
	switch {
	case b.idleWanted && b.mapped && b.idleObj == nil:
		if b.idleMgr == nil {
			logWindow("wayland-idle requested but compositor does not advertise zwp_idle_inhibit_manager_v1")
			return
		}
		obj, err := b.idleMgr.CreateInhibitor(b.surface)
		if err != nil {
			logWindow("wayland idle inhibitor failed: %v", err)
			return
		}
		b.mu.Lock()
		b.idleObj = obj
		b.mu.Unlock()
		logWindow("wayland idle inhibitor created on main window surface")
	case (!b.idleWanted || !b.mapped) && b.idleObj != nil:
		_ = b.idleObj.Destroy()
		b.mu.Lock()
		b.idleObj = nil
		b.mu.Unlock()
		logWindow("wayland idle inhibitor destroyed")
	}
}

func (b *wlBackend) draw() {
	if b.surface == nil {
		return
	}
	m, _ := b.w.snapshot()
	img := b.r.Render(m, b.hover)
	data := rgbaToBGRA(img.Pix)
	size := len(data)

	fd, err := unix.MemfdCreate("keep-awake-frame-shm", unix.MFD_CLOEXEC)
	if err != nil {
		logWindow("memfd: %v", err)
		return
	}
	f := os.NewFile(uintptr(fd), "keep-awake-frame-shm")
	defer f.Close()
	if err := f.Truncate(int64(size)); err != nil {
		logWindow("truncate shm: %v", err)
		return
	}
	buf, err := syscall.Mmap(fd, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		logWindow("mmap shm: %v", err)
		return
	}
	copy(buf, data)
	_ = syscall.Munmap(buf)

	pool, err := b.shm.CreatePool(fd, int32(size))
	if err != nil {
		logWindow("shm pool: %v", err)
		return
	}
	wlbuf, err := pool.CreateBuffer(0, Width, Height, Width*4, uint32(client.ShmFormatArgb8888))
	_ = pool.Destroy()
	if err != nil {
		logWindow("shm buffer: %v", err)
		return
	}
	wlbuf.SetReleaseHandler(func(client.BufferReleaseEvent) {
		_ = wlbuf.Destroy()
	})
	_ = b.surface.Attach(wlbuf, 0, 0)
	_ = b.surface.DamageBuffer(0, 0, Width, Height)
	_ = b.surface.Commit()
}

func (b *wlBackend) roundTrip() error {
	done := false
	cb, err := b.display.Sync()
	if err != nil {
		return err
	}
	cb.SetDoneHandler(func(client.CallbackDoneEvent) { done = true })
	for !done {
		if err := b.display.Context().Dispatch(); err != nil {
			return fmt.Errorf("dispatch: %w", err)
		}
	}
	return nil
}
