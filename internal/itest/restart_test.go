//go:build headless

package itest

import (
	"fmt"
	"testing"
)

// swm restarted while no monitor is there, as from another VT, puts windows
// back on their tags once one is.
func TestRestartWithoutMonitor(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("tag", "3")
	s.expectState("a on tag 3", occupied(left, 3))

	c.enableOutputs()
	s.expectOutputs()
	s.stopSwm()
	s.startSwm()
	c.enableOutputs(left)
	s.expectState("a still on tag 3", occupied(left, 3))
}

// The focused window closing while swm restarts leaves the keyboard to the
// next one.
func TestFocusedWindowClosesDuringRestart(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })

	s.stopSwm()
	b.close()
	s.startSwm()
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
}

// A window that opens while swm restarts goes onto the tags shown, not onto
// tag 1.
func TestOpenDuringRestart(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	s.streamctl("view", "3")
	s.stopSwm()
	c.openWindow("a", red)
	s.startSwm()
	s.expect("window shows", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.expectState("window on the shown tag", occupied(left, 3))
}

// Floating windows stay stacked the way they were across a restart.
func TestRestartKeepsStacking(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	for _, w := range []windowSpec{
		{title: "a", rgb: red, w: 300, h: 200, fixed: true},
		{title: "b", rgb: green, w: 300, h: 200, fixed: true},
		{title: "c", rgb: blue, w: 300, h: 200, fixed: true},
	} {
		c.open(w)
		s.expect(w.title+" on top", colours(probe{name: w.title, x: 0.5, y: 0.5, rgb: w.rgb}))
	}
	s.streamctl("focus", "next")
	s.streamctl("focus", "next")
	s.expect("a raised", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))

	s.stopSwm()
	s.startSwm()
	s.streamctl("mode", "normal") // answered once swm has the windows back
	s.expect("a still on top", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
}

// It takes the keyboard as well, as any new window does.
func TestOpenDuringRestartTakesFocus(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.stopSwm()
	b := c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	s.startSwm()
	s.expect("b on top", colours(probe{name: "b", x: 0.5, y: 0.5, rgb: green}))
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	b.close()
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
}

// Windows that open while no monitor is there come in that order once one is, the
// last one focused, also if swm restarts before that and river lists them in another.
func TestOpenWithoutMonitorThenRestart(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			s := startSession(t, config)
			c := s.connect()
			kb := c.watchKeyboard()
			first := c.openWindow("first", green)
			c.await("the first window did not get the keyboard", func() bool { return kb.focus == first.surface })
			c.enableOutputs()
			s.expectOutputs()
			a := c.openWindow("a", red)
			s.streamctl("mode", "normal") // swm has seen it once this is answered
			first.close()
			s.streamctl("mode", "normal")
			b := c.openWindow("b", blue)
			s.streamctl("mode", "normal")
			s.streamctl("mode", "normal")
			if restart {
				s.stopSwm()
				s.startSwm()
			}
			c.enableOutputs(left)
			s.expectOutputs(left)
			c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
			s.expect("b, then a", colours(
				probe{name: b.title, x: 0.25, y: 0.5, rgb: blue},
				probe{name: a.title, x: 0.75, y: 0.5, rgb: red},
			))
		})
	}
}

// A dialog that opens while no monitor is there still belongs to its window if swm
// restarts before one is: it floats over that window, and ends its fullscreen.
func TestDialogWithoutMonitor(t *testing.T) {
	for _, tt := range []struct {
		name   string
		asks   bool // a asks for fullscreen while no monitor is there, not before
		nested bool // it's the dialog of a dialog of a
		closes bool // the window it belongs to closes, while swm restarts if it does
		before bool // river lists it before a, in the place of a window that closed
	}{
		{name: "of a fullscreen window"},
		{name: "of one that asks for fullscreen", asks: true},
		{name: "before one that asks for fullscreen", asks: true, before: true},
		{name: "of a dialog", nested: true},
		{name: "of a dialog that closes", nested: true, closes: true},
		{name: "of a dialog that closes, before a", nested: true, closes: true, before: true},
		{name: "of a window that closes", closes: true},
	} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, restart %v", tt.name, restart), func(t *testing.T) {
				s := startSession(t, config)
				c := s.connect()
				kb := c.watchKeyboard()
				var first *window
				if tt.before {
					first = c.openWindow("first", green)
					c.await("the first window did not get the keyboard", func() bool { return kb.focus == first.surface })
				}
				b := c.openWindow("b", green)
				c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
				a := c.openWindow("a", red)
				c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
				parent := a
				if tt.nested {
					parent = c.open(windowSpec{title: "parent", rgb: green, w: 300, h: 200, parent: a})
					c.await("the first dialog did not get the keyboard", func() bool { return kb.focus == parent.surface })
				}
				if tt.before {
					first.close()
				}
				if !tt.asks {
					a.askFullscreen("")
					s.expect("a fullscreen", covers("a", red, 0, 1))
				}

				c.enableOutputs()
				s.expectOutputs()
				if tt.asks {
					a.askFullscreen("")
				}
				d := c.open(windowSpec{title: "d", rgb: blue, w: 300, h: 200, parent: parent})
				s.streamctl("mode", "normal") // swm has seen it once this is answered
				s.streamctl("mode", "normal")
				if restart {
					s.stopSwm()
				}
				if tt.closes {
					parent.close()
				}
				if restart {
					s.startSwm()
				}
				c.enableOutputs(left)
				s.expectOutputs(left)

				c.await("d did not get the keyboard", func() bool { return kb.focus == d.surface })
				edge := probe{name: "a's border", x: 0, y: 0.5, dx: border / 2, rgb: cyan}
				if tt.closes && !tt.nested {
					edge = probe{name: "d's border", x: 0, y: 0.5, dx: border / 2, rgb: magenta} // no longer a dialog
				}
				s.expect("d next to b", colours(edge,
					probe{name: "d", x: 0.25, y: 0.5, rgb: blue},
					probe{name: "b", x: 0.75, y: 0.5, rgb: green},
				))
			})
		}
	}
}

// A dialog from before a restart still belongs to its window, so one that it opens
// ends that window's fullscreen.
func TestDialogOfDialogAfterRestart(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	d := c.open(windowSpec{title: "d", rgb: green, w: 300, h: 200, parent: a})
	c.await("d did not get the keyboard", func() bool { return kb.focus == d.surface })
	a.askFullscreen("")
	s.expect("a fullscreen", covers("a", red, 0, 1))
	for range 2 {
		s.stopSwm()
		s.startSwm()
		s.streamctl("mode", "normal") // answered once swm has the windows back
	}

	e := c.open(windowSpec{title: "e", rgb: blue, w: 300, h: 200, parent: d})
	c.await("e did not get the keyboard", func() bool { return kb.focus == e.surface })
	s.expect("e over a", colours(
		probe{name: "a's border", x: 0, y: 0.5, dx: border / 2, rgb: cyan},
		probe{name: "e", x: 0.5, y: 0.5, rgb: blue},
	))
}
