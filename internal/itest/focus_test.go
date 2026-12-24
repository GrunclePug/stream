//go:build headless

package itest

import (
	"testing"

	"github.com/grunclepug/stream/internal/itest/proto"
)

// keyboardAwayFromPointer opens two windows side by side, with the pointer over
// b, on the left, and moves the focus back to a with the keyboard. b slid under
// the pointer when it opened.
func (s *session) keyboardAwayFromPointer(c *client, kb *keyboard) (a, b *window) {
	s.t.Helper()
	a = c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	c.movePointer(300, 300, outputW, outputH)
	s.streamctl("mode", "normal")
	b = c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	s.expect("b under the pointer", colours(probe{name: "b", x: 0.25, y: 0.5, rgb: green}))
	s.streamctl("focus", "next")
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
	return a, b
}

// A bump of the mouse over a window that slid under the pointer doesn't focus
// it, so the next command acts on the window with the keyboard.
func TestNudgeKeepsFocus(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	a, b := s.keyboardAwayFromPointer(c, kb)

	c.movePointer(305, 305, outputW, outputH)
	s.streamctl("close")
	c.await("swm did not close the window with the keyboard", func() bool { return a.closed })
	if b.closed {
		t.Error("swm closed the window under the pointer")
	}

	// Moving onto another window still focuses it.
	c.movePointer(3*outputW/4, 300, outputW, outputH)
	s.streamctl("mode", "normal")
	c.movePointer(300, 300, outputW, outputH)
	c.await("hovering b did not focus it", func() bool { return kb.focus == b.surface })
}

// The same bump while a launcher covers the pointer doesn't change which window
// has the keyboard once it closes.
func TestNudgeUnderLauncher(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	a, _ := s.keyboardAwayFromPointer(c, kb)
	c.movePointer(outputW/2-20, outputH/2, outputW, outputH) // still on b
	s.streamctl("mode", "normal")
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })

	l := c.openLayer(proto.ZwlrLayerShellV1LayerTop, proto.ZwlrLayerSurfaceV1KeyboardInteractivityExclusive)
	c.await("launcher did not get the keyboard", func() bool { return kb.focus == l.surface })
	s.expect("launcher over the pointer", colours(probe{name: "launcher", x: 0.5, y: 0.5, rgb: blue}))
	c.movePointer(outputW/2-15, outputH/2, outputW, outputH)
	l.close()
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
	s.streamctl("mode", "normal")
	c.movePointer(outputW/2-20, outputH/2, outputW, outputH)
	s.streamctl("mode", "normal")
	s.expectState("a is still focused", focusedTitle(left, "a"))
}

// Clicking the focused window takes the keyboard back from an overlay that only
// has it on demand, such as a bar's menu.
func TestClickTakesKeyboardFromOverlay(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	w := c.openWindow("a", red)
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })
	c.movePointer(100, 100, outputW, outputH)
	s.streamctl("mode", "normal")

	l := c.openLayer(proto.ZwlrLayerShellV1LayerTop, proto.ZwlrLayerSurfaceV1KeyboardInteractivityOnDemand)
	c.await("overlay did not get the keyboard", func() bool { return kb.focus == l.surface })
	c.click()
	c.await("window did not get the keyboard back", func() bool { return kb.focus == w.surface })
}
