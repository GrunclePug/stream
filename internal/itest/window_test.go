//go:build headless

package itest

import "testing"

// Of two fullscreen windows, the focused one is on top.
func TestFullscreenOverFullscreen(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("toggle-fullscreen")
	s.expect("a fullscreen", colours(probe{name: "a", x: 0, y: 0.5, rgb: red}))

	kb := c.watchKeyboard()
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	s.streamctl("toggle-fullscreen")
	s.expect("b fullscreen over a", colours(probe{name: "b", x: 0, y: 0.5, rgb: green}))
}

// The window monocle shows stays when a floating window opens over it.
func TestFloatingOverMonocle(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	s.streamctl("layout", "monocle")
	c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.1, y: 0.5, rgb: red}))
	b := c.openWindow("b", green)
	s.expect("b covers a", colours(probe{name: "b", x: 0.1, y: 0.5, rgb: green}))

	c.open(windowSpec{title: "dialog", rgb: blue, w: 300, h: 200, fixed: true, parent: b})
	s.expect("a dialog over b", colours(
		probe{name: "dialog", x: 0.5, y: 0.5, rgb: blue},
		probe{name: "b", x: 0.1, y: 0.5, rgb: green},
	))
}

// A dialog whose window is on a tag that isn't shown opens in the middle of the
// screen.
func TestDialogOfHiddenWindow(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	a := c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("view", "2")

	c.open(windowSpec{title: "dialog", rgb: blue, w: 300, h: 200, fixed: true, parent: a})
	s.expect("dialog in the middle", colours(
		probe{name: "dialog", x: 0.5, y: 0.5, rgb: blue},
		probe{name: "corner", x: 0, y: 0, dx: border, rgb: black},
	))
}

// A dialog bigger than its window opens entirely on the screen.
func TestDialogStaysOnScreen(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	a := c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	c.openWindow("b", green)
	c.openWindow("c", green)
	s.expect("a at the bottom right", colours(
		probe{name: "b", x: 0.75, y: 0.25, rgb: green},
		probe{name: "a", x: 0.75, y: 0.75, rgb: red},
	))

	c.open(windowSpec{title: "dialog", rgb: blue, w: 800, h: 500, fixed: true, parent: a})
	s.expect("dialog up to the edges", colours(
		probe{name: "dialog", x: 0.75, y: 0.75, rgb: blue},
		probe{name: "right border", x: 1, y: 0.75, dx: -border / 2, rgb: magenta},
		probe{name: "bottom border", x: 0.75, y: 0.998, rgb: magenta},
	))
}

// A window that takes its time to leave fullscreen still gets its floating size
// back.
func TestSlowWindowLeavesFullscreen(t *testing.T) {
	s := startSession(t, config+"rule -app-id slow float\n")
	c := s.connect()
	w := c.open(windowSpec{title: "slow", appID: "slow", rgb: red, w: 300, h: 200})
	floating := colours(
		probe{name: "slow", x: 0.5, y: 0.5, rgb: red},
		probe{name: "left of it", x: 0.3, y: 0.5, rgb: black},
		probe{name: "right of it", x: 0.7, y: 0.5, rgb: black},
	)
	s.expect("floating", floating)
	s.streamctl("toggle-fullscreen")
	s.expect("fullscreen", colours(probe{name: "slow", x: 0, y: 0, rgb: red}))

	w.stall()
	s.streamctl("toggle-fullscreen")
	// These wait for river to give up on the window and for swm to look at the
	// windows again.
	s.streamctl("mode", "normal")
	s.streamctl("mode", "normal")
	w.resume()
	s.expect("floating again", floating)
}

// A window that a rule sends to a hidden tag is told its size right away, so it
// can start.
func TestOpenOnHiddenTag(t *testing.T) {
	s := startSession(t, config+"rule -app-id elsewhere tag 3\n")
	c := s.connect()
	w := c.open(windowSpec{title: "a", appID: "elsewhere", rgb: red})
	c.await("window was not configured", func() bool { return w.curW > 0 })
	s.expectState("window on tag 3", occupied(left, 3))
	s.expect("window hidden", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: black}))
	s.streamctl("view", "3")
	s.expect("window tiled", colours(probe{name: "a", x: 0.02, y: 0.5, rgb: red}))
}

// Resizing a floating window from its top left corner leaves the bottom right
// one where it was, also when the window rounds its size.
func TestResizeKeepsCorner(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	c.open(windowSpec{title: "a", rgb: red, cell: 37})
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("toggle-float")

	// Its 34×19 cells end at 1262,707, and its border 4 px further.
	corner := colours(
		probe{name: "a", x: 1260. / outputW, y: 705. / outputH, rgb: red},
		probe{name: "right border", x: 1264. / outputW, y: 600. / outputH, rgb: magenta},
		probe{name: "bottom border", x: 1200. / outputW, y: 709. / outputH, rgb: magenta},
	)
	s.expect("a floats", corner)
	c.altDrag(btnRight, 100, 100, 300, 200, outputW, outputH)
	s.streamctl("mode", "normal") // the drag is over after these
	s.streamctl("mode", "normal")
	s.expect("a is smaller", colours(probe{name: "top left", x: 0.1, y: 0.1, rgb: black}))
	s.expect("the other corner stayed", corner)
}

// A window that is slow to follow a resize keeps that corner as well, also when
// it catches up after the button is released.
func TestSlowResizeKeepsCorner(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	w := c.open(windowSpec{title: "a", rgb: red, w: 400, h: 300})
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("toggle-float")
	s.streamctl("mode", "normal")
	corner := colours(
		probe{name: "a", x: 1270. / outputW, y: 710. / outputH, rgb: red},
	)
	s.expect("a floats", corner)

	w.stall()
	c.altDrag(btnRight, 100, 100, 300, 200, outputW, outputH)
	s.streamctl("mode", "normal")
	s.streamctl("mode", "normal")
	w.resume()
	s.expect("a is smaller", colours(probe{name: "top left", x: 0.1, y: 0.1, rgb: black}))
	s.expect("the other corner stayed", corner)
}
