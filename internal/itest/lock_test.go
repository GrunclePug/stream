//go:build headless

package itest

import (
	"context"
	"errors"
	"syscall"
	"testing"

	"github.com/grunclepug/stream/internal/itest/proto"
)

// A focused border only tells us which window swm chose. Check where
// river actually sends the keyboard, without moving the pointer.
func TestUnlockRestoresKeyboardFocus(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	w := c.openWindow("a", red)
	kb := c.watchKeyboard()
	c.await("window did not get keyboard focus", func() bool { return kb.focus == w.surface })

	l := c.lock(kb)
	l.unlock()
	c.await("window did not regain keyboard focus after unlock", func() bool { return kb.focus == w.surface })
	c.do(func() {
		c.keyboard.Key(c.now(), keyK, 1)
		c.keyboard.Key(c.now(), keyK, 0)
	})
	c.await("window did not receive k after unlock", func() bool {
		return kb.pressed == keyK && kb.target == w.surface
	})
}

// While the session is locked, keys go to the lock screen and not to swm's
// bindings, also when swm restarts meanwhile.
func TestRestartWhileLocked(t *testing.T) {
	s := startSession(t, config+"bind Alt+Return view 3\nbind Alt+k view 5\n")
	c := s.connect()
	kb := c.watchKeyboard()
	w := c.openWindow("a", red)
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })
	l := c.lock(kb)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		s.endSwm(sig)
		s.startSwm()
		s.streamctl("mode", "normal") // swm has set up its bindings after this
		c.do(func() { kb.pressed = 0 })
		c.altKey(keyReturn)
		c.await("the lock screen did not get the key after "+sig.String(), func() bool {
			return kb.pressed == keyReturn && kb.target == l.surface
		})
	}
	l.unlock()
	s.streamctl("mode", "normal")
	c.altKey(keyReturn)
	s.expectState("bindings work after unlocking", shownTags(left, 3))

	// Unlocking while swm is down counts too.
	l = c.lock(kb)
	s.stopSwm()
	l.unlock()
	s.startSwm()
	s.streamctl("mode", "normal")
	c.altKey(keyK)
	s.expectState("bindings work after unlocking without swm", shownTags(left, 5))
}

// Waking the screen with the mouse doesn't move the focus to the window under
// the pointer.
func TestMouseMovesWhileLocked(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	a, _ := s.keyboardAwayFromPointer(c, kb)

	l := c.lock(kb)
	c.movePointer(320, 320, outputW, outputH)
	c.do(func() { a.top.SetTitle("changed") }) // starts a manage sequence
	s.streamctl("mode", "normal")
	c.movePointer(330, 330, outputW, outputH)
	l.unlock()
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
	c.movePointer(335, 335, outputW, outputH)
	s.streamctl("mode", "normal")
	s.expectState("a is still focused", focusedTitle(left, "changed"))
}

// Locking ends a drag: the pointer moves nothing behind the lock screen.
func TestLockWhileDragging(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	w := c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })

	c.movePointer(outputW/2, outputH/2, outputW, outputH)
	c.altPress(btnLeft)
	s.streamctl("mode", "normal")
	l := c.lock(kb)
	c.movePointer(200, 150, outputW, outputH)
	s.streamctl("mode", "normal")
	c.altRelease(btnLeft)
	l.unlock()
	s.expect("window where it was", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
}

// river 0.5.2 crashes when swm restarts at the lock screen and the last drag
// started as the session locked, unless swm ended that drag.
func TestRestartAfterDragWhileLocking(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	w := c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })

	c.movePointer(outputW/2, outputH/2, outputW, outputH)
	s.streamctl("mode", "normal")
	s.swm.cmd.Process.Signal(syscall.SIGSTOP) // so the lock comes before the drag
	c.altPress(btnLeft)
	if _, _, err := s.screenshot(); err != nil { // river has seen the button once it answers
		t.Fatal(err)
	}
	l := c.lock(kb)
	s.swm.cmd.Process.Signal(syscall.SIGCONT)
	s.streamctl("mode", "normal")
	c.altRelease(btnLeft)
	s.stopSwm()
	l.unlock()
	s.startSwm()
	c.await("window did not get the keyboard back", func() bool { return kb.focus == w.surface })
}

// lock locks the session with a lock screen that has the keyboard kb follows.
func (c *client) lock(kb *keyboard) *lockScreen {
	c.t.Helper()
	if !c.lockMgr.IsSet() || !c.output.IsSet() {
		c.t.Fatal("need a session lock manager and an output")
	}
	l := &lockScreen{c: c}
	c.do(func() {
		l.obj = c.lockMgr.Lock()
		l.obj.SetUserData(l)
		l.surface = c.compositor.CreateSurface()
		l.role = l.obj.GetLockSurface(l.surface, c.output)
		l.role.SetUserData(l)
	})
	c.await("lock screen did not get keyboard focus", func() bool {
		return l.locked && kb.focus == l.surface
	})
	return l
}

func (l *lockScreen) unlock() {
	l.c.t.Helper()
	l.c.do(func() {
		l.obj.UnlockAndDestroy()
		l.role.Destroy()
		l.surface.Destroy()
	})
}

// await checks state owned by the event handlers between dispatches.
func (c *client) await(failure string, ready func() bool) {
	c.t.Helper()
	if err := waitFor(func() error {
		var ok bool
		c.do(func() { ok = ready() })
		if !ok {
			return errors.New(failure)
		}
		return nil
	}); err != nil {
		c.t.Fatal(err)
	}
}

// watchKeyboard follows which of the client's surfaces has the keyboard.
func (c *client) watchKeyboard() *keyboard {
	c.t.Helper()
	kb := &keyboard{}
	c.do(func() { c.seat.GetKeyboard().SetUserData(kb) })
	return kb
}

type keyboard struct {
	proto.WlKeyboardStub
	focus   proto.WlSurface
	pressed uint32
	target  proto.WlSurface
}

func (k *keyboard) HandleWlKeyboardKeymap(ctx context.Context, format uint32, fd int, size uint32) {
	syscall.Close(fd)
}

func (k *keyboard) HandleWlKeyboardEnter(ctx context.Context, serial uint32, surface proto.WlSurface, keys []byte) {
	k.focus = surface
}

func (k *keyboard) HandleWlKeyboardLeave(ctx context.Context, serial uint32, surface proto.WlSurface) {
	k.focus = proto.WlSurface{}
}

func (k *keyboard) HandleWlKeyboardKey(ctx context.Context, serial, time, key, state uint32) {
	if state == proto.WlKeyboardKeyStatePressed {
		k.pressed, k.target = key, k.focus
	}
}

type lockScreen struct {
	c       *client
	obj     proto.ExtSessionLockV1
	surface proto.WlSurface
	role    proto.ExtSessionLockSurfaceV1
	locked  bool
}

func (l *lockScreen) HandleExtSessionLockV1Locked(ctx context.Context) {
	l.locked = true
}

func (l *lockScreen) HandleExtSessionLockV1Finished(ctx context.Context) {
	l.c.fail(errors.New("river refused the session lock"))
}

func (l *lockScreen) HandleExtSessionLockSurfaceV1Configure(ctx context.Context, serial, width, height uint32) {
	l.role.AckConfigure(serial)
	buf, err := l.c.solidBuffer(int32(width), int32(height), 0)
	if err != nil {
		l.c.fail(err)
		return
	}
	l.surface.Attach(buf, 0, 0)
	l.surface.Commit()
	buf.Destroy()
}
