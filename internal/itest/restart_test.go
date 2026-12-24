//go:build headless

package itest

import "testing"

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
