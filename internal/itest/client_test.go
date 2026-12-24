//go:build headless

package itest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"hazelnut.eclair.cafe/wlcl"

	"github.com/grunclepug/stream/internal/itest/proto"
)

// client is a Wayland client in the session: it opens windows filled with a
// solid colour, so screenshots show exactly where each one is, and drives a
// virtual keyboard and pointer.
//
// One goroutine runs conn.Dispatch and owns every event handler. The test
// goroutine creates objects and sends requests only inside conn.DoSync, which
// waits until no handler runs, and then flushes.
type client struct {
	proto.WlRegistryStub
	proto.XdgWmBaseStub

	t      *testing.T
	conn   *wlcl.Connection
	shmDir string
	start  time.Time

	display    proto.WlDisplay
	registry   proto.WlRegistry
	compositor proto.WlCompositor
	shm        proto.WlShm
	wmBase     proto.XdgWmBase
	seat       proto.WlSeat
	output     proto.WlOutput            // the last one listed
	wlOutputs  map[string]proto.WlOutput // by name
	lockMgr    proto.ExtSessionLockManagerV1
	layerShell proto.ZwlrLayerShellV1
	outputs    outputManager
	vkbdMgr    proto.ZwpVirtualKeyboardManagerV1
	vptrMgr    proto.ZwlrVirtualPointerManagerV1

	keyboard proto.ZwpVirtualKeyboardV1
	pointer  proto.ZwlrVirtualPointerV1

	errMu sync.Mutex
	err   error // the first error inside a handler
}

// connect connects to the session's compositor, binds the globals the tests
// need and starts dispatching. The connection closes when the test ends.
func (s *session) connect() *client {
	t := s.t
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), settle)
	defer cancel()
	conn, err := dial(ctx, filepath.Join(s.runtime, s.display))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	c := &client{t: t, conn: conn, shmDir: s.runtime, start: time.Now(), wlOutputs: map[string]proto.WlOutput{}}
	c.display = proto.CreateDisplay(conn)
	c.registry = c.display.GetRegistry()
	c.registry.SetUserData(c)
	if err := wlcl.Roundtrip(ctx, c.display); err != nil {
		conn.Close()
		t.Fatalf("roundtrip: %v", err)
	}
	for _, g := range []struct {
		name string
		set  bool
	}{
		{proto.WlCompositorName, c.compositor.IsSet()},
		{proto.WlShmName, c.shm.IsSet()},
		{proto.XdgWmBaseName, c.wmBase.IsSet()},
		{proto.WlSeatName, c.seat.IsSet()},
		{proto.ZwpVirtualKeyboardManagerV1Name, c.vkbdMgr.IsSet()},
		{proto.ZwlrVirtualPointerManagerV1Name, c.vptrMgr.IsSet()},
	} {
		if !g.set {
			conn.Close()
			t.Fatalf("the compositor has no %s", g.name)
		}
	}
	c.wmBase.SetUserData(c)
	c.keyboard = c.vkbdMgr.CreateVirtualKeyboard(c.seat)
	if err := c.sendKeymap(); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	c.pointer = c.vptrMgr.CreateVirtualPointer(c.seat)

	dctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		for {
			if err := conn.Dispatch(dctx); err != nil {
				done <- err
				return
			}
		}
	}()
	t.Cleanup(func() {
		stop()
		err := <-done
		conn.Close()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("dispatch: %v", err)
		}
		if err := c.handlerErr(); err != nil {
			t.Errorf("client: %v", err)
		}
	})
	c.flush()
	return c
}

// dial connects to the socket at path. It doesn't use wlcl.Connect, which
// would take a WAYLAND_SOCKET the test inherited over path.
func dial(ctx context.Context, path string) (*wlcl.Connection, error) {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	f, err := nc.(*net.UnixConn).File()
	nc.Close()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fd, err := passFD(f)
	if err != nil {
		return nil, err
	}
	return wlcl.ConnectToFD(fd)
}

func (c *client) HandleWlRegistryGlobal(ctx context.Context, name uint32, iface string, version uint32) {
	switch iface {
	case proto.WlCompositorName:
		c.compositor = proto.As[proto.WlCompositor](c.registry.Bind(name, iface, 4))
	case proto.WlShmName:
		c.shm = proto.As[proto.WlShm](c.registry.Bind(name, iface, 1))
	case proto.XdgWmBaseName:
		c.wmBase = proto.As[proto.XdgWmBase](c.registry.Bind(name, iface, 1))
	case proto.WlSeatName:
		if !c.seat.IsSet() {
			c.seat = proto.As[proto.WlSeat](c.registry.Bind(name, iface, 1))
		}
	case proto.WlOutputName:
		c.output = proto.As[proto.WlOutput](c.registry.Bind(name, iface, 4)) // the first with names
		c.output.SetUserData(&namedOutput{c: c, obj: c.output})
	case proto.ExtSessionLockManagerV1Name:
		c.lockMgr = proto.As[proto.ExtSessionLockManagerV1](c.registry.Bind(name, iface, 1))
	case proto.ZwlrLayerShellV1Name:
		c.layerShell = proto.As[proto.ZwlrLayerShellV1](c.registry.Bind(name, iface, 4)) // the first with on-demand focus
	case proto.ZwlrOutputManagerV1Name:
		c.outputs.obj = proto.As[proto.ZwlrOutputManagerV1](c.registry.Bind(name, iface, 1))
		c.outputs.obj.SetUserData(&c.outputs)
	case proto.ZwpVirtualKeyboardManagerV1Name:
		c.vkbdMgr = proto.As[proto.ZwpVirtualKeyboardManagerV1](c.registry.Bind(name, iface, 1))
	case proto.ZwlrVirtualPointerManagerV1Name:
		c.vptrMgr = proto.As[proto.ZwlrVirtualPointerManagerV1](c.registry.Bind(name, iface, 1))
	}
}

func (c *client) HandleXdgWmBasePing(ctx context.Context, serial uint32) {
	c.wmBase.Pong(serial)
}

func (c *client) fail(err error) {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	if c.err == nil {
		c.err = err
	}
}

func (c *client) handlerErr() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

// do runs fn with the dispatching goroutine held off, then flushes.
func (c *client) do(fn func()) {
	c.t.Helper()
	c.conn.DoSync(fn)
	c.flush()
}

func (c *client) flush() {
	c.t.Helper()
	if err := c.conn.Flush(); err != nil {
		c.t.Fatalf("flush: %v", err)
	}
	if err := c.handlerErr(); err != nil {
		c.t.Fatalf("client: %v", err)
	}
}

// shmFile returns an unlinked file of size bytes in the runtime directory,
// for wl_shm pools and the keymap.
func (c *client) shmFile(size int) (*os.File, error) {
	f, err := os.CreateTemp(c.shmDir, "shm-")
	if err != nil {
		return nil, err
	}
	os.Remove(f.Name())
	if err := f.Truncate(int64(size)); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// passFD returns a duplicate of f's descriptor for a request, which takes
// ownership of what it is given. The duplicate is close-on-exec from the
// start, so programs the test runs meanwhile don't inherit it.
func passFD(f *os.File) (int, error) {
	fd, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_DUPFD_CLOEXEC, 0)
	if errno != 0 {
		return -1, fmt.Errorf("dup: %w", errno)
	}
	return int(fd), nil
}

// keymap is the US layout from the system's xkeyboard-config, where Alt is
// Mod1.
const keymap = `xkb_keymap {
	xkb_keycodes { include "evdev+aliases(qwerty)" };
	xkb_types    { include "complete" };
	xkb_compat   { include "complete" };
	xkb_symbols  { include "pc+us+inet(evdev)" };
};
`

func (c *client) sendKeymap() error {
	data := append([]byte(keymap), 0)
	f, err := c.shmFile(len(data))
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteAt(data, 0); err != nil {
		return err
	}
	fd, err := passFD(f)
	if err != nil {
		return err
	}
	const formatXKBV1 = 1
	c.keyboard.Keymap(formatXKBV1, fd, uint32(len(data)))
	return nil
}

// Evdev key codes (linux/input-event-codes.h) and xkb modifier masks.
const (
	keyLeftAlt = 56
	keyReturn  = 28
	keyK       = 37

	modMask1 = 1 << 3 // Mod1, Alt

	btnLeft  = 0x110
	btnRight = 0x111
)

func (c *client) now() uint32 { return uint32(time.Since(c.start).Milliseconds()) }

// altKey presses and releases key with Alt held, as a person would.
func (c *client) altKey(key uint32) {
	c.do(func() {
		kb := c.keyboard
		kb.Key(c.now(), keyLeftAlt, 1)
		kb.Modifiers(modMask1, 0, 0, 0)
		kb.Key(c.now(), key, 1)
		kb.Key(c.now(), key, 0)
		kb.Key(c.now(), keyLeftAlt, 0)
		kb.Modifiers(0, 0, 0, 0)
	})
}

// movePointer puts the pointer at x, y on an output of size w×h.
func (c *client) movePointer(x, y, w, h int) {
	c.do(func() {
		c.pointer.MotionAbsolute(c.now(), uint32(x), uint32(y), uint32(w), uint32(h))
		c.pointer.Frame()
	})
}

// click presses and releases the left button.
func (c *client) click() {
	c.do(func() {
		c.pointer.Button(c.now(), btnLeft, 1)
		c.pointer.Frame()
		c.pointer.Button(c.now(), btnLeft, 0)
		c.pointer.Frame()
	})
}

// altDrag drags from one point to another with Alt and button held, on an
// output of size w×h.
func (c *client) altDrag(button uint32, x0, y0, x1, y1, w, h int) {
	c.t.Helper()
	c.movePointer(x0, y0, w, h)
	c.altPress(button)
	c.movePointer(x1, y1, w, h)
	c.altRelease(button)
}

// altPress presses Alt and button, and altRelease lets them go.
func (c *client) altPress(button uint32) {
	c.do(func() {
		c.keyboard.Key(c.now(), keyLeftAlt, 1)
		c.keyboard.Modifiers(modMask1, 0, 0, 0)
		c.pointer.Button(c.now(), button, 1)
		c.pointer.Frame()
	})
}

func (c *client) altRelease(button uint32) {
	c.do(func() {
		c.pointer.Button(c.now(), button, 0)
		c.pointer.Frame()
		c.keyboard.Key(c.now(), keyLeftAlt, 0)
		c.keyboard.Modifiers(0, 0, 0, 0)
	})
}

// windowSpec is what a test window looks like and asks for.
type windowSpec struct {
	title  string
	appID  string // stream-itest when empty
	rgb    uint32
	w, h   int32   // the size it takes when it may choose; 200x200 when 0
	fixed  bool    // it takes no other size, so it floats
	cell   int32   // it only takes multiples of this size, as terminals do
	parent *window // it's a dialog of this window

	fullscreen askTime // when it asks for fullscreen while opening
	monitor    string  // the monitor it names then, if any
}

// askTime is when a window that is opening asks for fullscreen.
type askTime int

const (
	never        askTime = iota
	atOnce               // before it's told a size
	beforeBuffer         // when it's told a size, before it shows, as SDL 2 does
	afterBuffer          // as soon as it shows, as SDL 3 does for a display mode
)

// openWait is longer than swm takes a window for just opening.
const openWait = 2500 * time.Millisecond

// configure is a size swm asked a window to take.
type configure struct {
	serial uint32
	w, h   int32
}

// window is a toplevel that fills whatever size it is given with one colour.
type window struct {
	proto.XdgToplevelStub
	windowSpec

	c       *client
	surface proto.WlSurface
	xdgSurf proto.XdgSurface
	top     proto.XdgToplevel
	buffer  proto.WlBuffer

	pendingW, pendingH int32
	curW, curH         int32

	// A stalled window leaves configures unanswered, in held, until resume.
	stalled bool
	held    []configure

	closed bool // swm asked it to close
	gone   bool // close destroyed it
}

func (w *window) HandleXdgToplevelClose(ctx context.Context) { w.closed = true }

// close destroys the window, as a program that exits does.
func (w *window) close() {
	w.c.t.Helper()
	w.c.do(func() {
		w.gone = true
		w.top.Destroy()
		w.xdgSurf.Destroy()
		w.surface.Destroy()
	})
}

// askFullscreen asks for fullscreen, on the monitor named or, with "", on any.
func (w *window) askFullscreen(monitor string) {
	w.c.t.Helper()
	w.c.do(func() {
		o, ok := w.c.wlOutputs[monitor]
		if !ok && monitor != "" {
			w.c.t.Errorf("no monitor %s", monitor)
		}
		w.top.SetFullscreen(o)
	})
}

// leaveFullscreen asks to leave fullscreen.
func (w *window) leaveFullscreen() {
	w.c.t.Helper()
	w.c.do(func() { w.top.UnsetFullscreen() })
}

// stall makes the window stop answering configures, as a busy program does.
func (w *window) stall() {
	w.c.t.Helper()
	w.c.do(func() { w.stalled = true })
}

// resume answers the last configure that came in since stall.
func (w *window) resume() {
	w.c.t.Helper()
	w.c.do(func() {
		w.stalled = false
		if n := len(w.held); n > 0 {
			w.answer(w.held[n-1])
			w.held = nil
		}
	})
}

// answerHeld answers the configures that came in since stall with a new size,
// oldest first, and calls shown with the size after each. river doesn't tell swm
// about a late answer in the 100 ms after a manage sequence, and a screenshot
// starts two, so it waits that out.
func (w *window) answerHeld(shown func(width, height int32)) {
	w.c.t.Helper()
	var held []configure
	w.c.do(func() { held, w.held = w.held, nil })
	for _, cfg := range held {
		if cfg.w == w.curW && cfg.h == w.curH {
			continue
		}
		time.Sleep(300 * time.Millisecond)
		w.c.do(func() { w.answer(cfg) })
		shown(cfg.w, cfg.h)
	}
}

// openWindow maps a new window filled with rgb (0xRRGGBB).
func (c *client) openWindow(title string, rgb uint32) *window {
	c.t.Helper()
	return c.open(windowSpec{title: title, rgb: rgb})
}

func (c *client) open(spec windowSpec) *window {
	c.t.Helper()
	if spec.appID == "" {
		spec.appID = "stream-itest"
	}
	if spec.w == 0 {
		spec.w, spec.h = 200, 200
	}
	w := &window{c: c, windowSpec: spec}
	c.do(func() {
		w.surface = c.compositor.CreateSurface()
		w.xdgSurf = c.wmBase.GetXdgSurface(w.surface)
		w.xdgSurf.SetUserData(w)
		w.top = w.xdgSurf.GetToplevel()
		w.top.SetUserData(w)
		w.top.SetTitle(w.title)
		w.top.SetAppId(w.appID)
		if w.parent != nil {
			w.top.SetParent(w.parent.top)
		}
		if w.fixed {
			w.top.SetMinSize(w.w, w.h)
			w.top.SetMaxSize(w.w, w.h)
		}
		if w.fullscreen == atOnce {
			w.top.SetFullscreen(c.wlOutputs[w.monitor])
		}
		w.surface.Commit()
	})
	return w
}

func (w *window) HandleXdgToplevelConfigure(ctx context.Context, width, height int32, states []byte) {
	w.pendingW, w.pendingH = width, height
}

func (w *window) HandleXdgSurfaceConfigure(ctx context.Context, serial uint32) {
	cfg := configure{serial, w.pendingW, w.pendingH}
	switch {
	case w.gone: // one can still arrive for a window that is gone
	case w.stalled:
		w.held = append(w.held, cfg)
	default:
		w.answer(cfg)
	}
}

func (w *window) answer(cfg configure) {
	if w.curW == 0 && w.fullscreen == beforeBuffer {
		w.top.SetFullscreen(w.c.wlOutputs[w.monitor])
	}
	if w.curW == 0 && w.fullscreen == afterBuffer {
		defer func() { w.top.SetFullscreen(w.c.wlOutputs[w.monitor]) }()
	}
	w.xdgSurf.AckConfigure(cfg.serial)
	width, height := cfg.w, cfg.h
	switch {
	case w.fixed, width <= 0, height <= 0:
		width, height = w.w, w.h
	case w.cell > 0:
		width, height = max(width/w.cell, 1)*w.cell, max(height/w.cell, 1)*w.cell
	}
	if width != w.curW || height != w.curH {
		buf, err := w.c.solidBuffer(width, height, w.rgb)
		if err != nil {
			w.c.fail(fmt.Errorf("buffer %dx%d: %w", width, height, err))
			return
		}
		old := w.buffer
		w.buffer, w.curW, w.curH = buf, width, height
		w.surface.Attach(buf, 0, 0)
		w.surface.DamageBuffer(0, 0, width, height)
		w.surface.Commit()
		if old.IsSet() {
			old.Destroy()
		}
		return
	}
	w.surface.Commit()
}

// layerSurface is an overlay in the middle of the screen, as a launcher has.
type layerSurface struct {
	proto.ZwlrLayerSurfaceV1Stub

	c       *client
	surface proto.WlSurface
	role    proto.ZwlrLayerSurfaceV1
	mapped  bool
	gone    bool // close destroyed it
}

// openLayer maps a surface on the given layer that wants the keyboard:
// exclusively, or on demand, which lets windows take it back.
func (c *client) openLayer(layer, interactivity uint32) *layerSurface {
	c.t.Helper()
	if !c.layerShell.IsSet() {
		c.t.Fatal("the compositor has no layer shell")
	}
	l := &layerSurface{c: c}
	c.do(func() {
		l.surface = c.compositor.CreateSurface()
		l.role = c.layerShell.GetLayerSurface(l.surface, proto.WlOutput{}, layer, "stream-itest")
		l.role.SetUserData(l)
		l.role.SetSize(200, 100)
		l.role.SetKeyboardInteractivity(interactivity)
		l.surface.Commit()
	})
	return l
}

func (l *layerSurface) close() {
	l.c.t.Helper()
	l.c.do(func() {
		l.gone = true
		l.role.Destroy()
		l.surface.Destroy()
	})
}

func (l *layerSurface) HandleZwlrLayerSurfaceV1Configure(ctx context.Context, serial, width, height uint32) {
	if l.gone {
		return // sent before river saw it go
	}
	l.role.AckConfigure(serial)
	if l.mapped {
		return
	}
	l.mapped = true
	buf, err := l.c.solidBuffer(int32(width), int32(height), blue)
	if err != nil {
		l.c.fail(err)
		return
	}
	l.surface.Attach(buf, 0, 0)
	l.surface.Commit()
}

// solidBuffer returns an XRGB8888 buffer of the given size filled with rgb.
func (c *client) solidBuffer(width, height int32, rgb uint32) (proto.WlBuffer, error) {
	stride := width * 4
	size := int(stride * height)
	f, err := c.shmFile(size)
	if err != nil {
		return proto.WlBuffer{}, err
	}
	defer f.Close()
	data, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return proto.WlBuffer{}, fmt.Errorf("mmap: %w", err)
	}
	px := []byte{byte(rgb), byte(rgb >> 8), byte(rgb >> 16), 0xff} // little-endian XRGB
	for i := 0; i < len(data); i += 4 {
		copy(data[i:], px)
	}
	if err := syscall.Munmap(data); err != nil {
		return proto.WlBuffer{}, fmt.Errorf("munmap: %w", err)
	}
	fd, err := passFD(f)
	if err != nil {
		return proto.WlBuffer{}, err
	}
	pool := c.shm.CreatePool(fd, int32(size))
	buf := pool.CreateBuffer(0, width, height, stride, proto.WlShmFormatXrgb8888)
	pool.Destroy()
	return buf, nil
}
