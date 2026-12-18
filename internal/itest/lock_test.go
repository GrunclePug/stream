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
	if !c.lockMgr.IsSet() || !c.output.IsSet() {
		t.Fatal("need a session lock manager and an output")
	}
	w := c.openWindow("a", red)
	var kb keyboard
	c.do(func() { c.seat.GetKeyboard().SetUserData(&kb) })
	c.await("window did not get keyboard focus", func() bool { return kb.focus == w.surface })

	l := &lockScreen{c: c}
	var lock proto.ExtSessionLockV1
	c.do(func() {
		lock = c.lockMgr.Lock()
		lock.SetUserData(l)
		l.surface = c.compositor.CreateSurface()
		l.role = lock.GetLockSurface(l.surface, c.output)
		l.role.SetUserData(l)
	})
	c.await("lock screen did not get keyboard focus", func() bool {
		return l.locked && kb.focus == l.surface
	})
	c.do(func() {
		lock.UnlockAndDestroy()
		l.role.Destroy()
		l.surface.Destroy()
	})
	c.await("window did not regain keyboard focus after unlock", func() bool { return kb.focus == w.surface })
	c.do(func() {
		c.keyboard.Key(c.now(), keyK, 1)
		c.keyboard.Key(c.now(), keyK, 0)
	})
	c.await("window did not receive k after unlock", func() bool {
		return kb.pressed == keyK && kb.target == w.surface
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
