//go:build headless

package itest

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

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

// The window monocle shows is on top after a switch to the floating layout.
func TestMonocleToFloating(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	s.streamctl("layout", "monocle")
	c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	c.openWindow("b", green)
	s.expect("b covers a", colours(probe{name: "b", x: 0.5, y: 0.5, rgb: green}))
	s.streamctl("focus", "next")
	s.expect("a covers b", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))

	s.streamctl("layout", "floating")
	s.expectState("floating layout", func(st wmState) error {
		if got := st.output(left).Layout; got != "floating" {
			return fmt.Errorf("layout %s", got)
		}
		return nil
	})
	s.expect("a still on top", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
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

// Showing that tag as well leaves the keyboard where it was.
func TestOpenOnHiddenTagThenShow(t *testing.T) {
	s := startSession(t, config+"rule -title b tag 2\n")
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	c.openWindow("b", green)
	s.expectState("b on tag 2", occupied(left, 1, 2))
	s.streamctl("toggle-view", "2")
	s.expect("b shows", colours(probe{name: "b", x: 0.25, y: 0.5, rgb: green}))
	s.expectState("a still focused", focusedTitle(left, "a"))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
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
// it catches up one size at a time after the button is released.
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
	c.movePointer(100, 100, outputW, outputH)
	c.altPress(btnRight)
	for _, x := range []int{200, 300} {
		c.movePointer(x, 50+x/2, outputW, outputH)
		s.streamctl("mode", "normal")
		s.streamctl("mode", "normal")
	}
	c.altRelease(btnRight)
	s.streamctl("mode", "normal")
	s.streamctl("mode", "normal")
	var widths []int32
	w.answerHeld(func(width, height int32) {
		widths = append(widths, width)
		left, top := float64(1276-width), float64(716-height)
		s.expect(fmt.Sprintf("the other corner stayed at %dx%d", width, height), colours(
			probe{name: "top left", x: (left + 2) / outputW, y: (top + 2) / outputH, rgb: red},
			probe{name: "left border", x: (left - 2) / outputW, y: 0.5, rgb: magenta},
			probe{name: "bottom right", x: 1274. / outputW, y: 714. / outputH, rgb: red},
			probe{name: "right border", x: 1278. / outputW, y: 0.6, rgb: magenta},
		))
	})
	if want := []int32{1172, 1072}; !slices.Equal(widths, want) {
		t.Errorf("asked to be %d wide, want %d", widths, want)
	}
}

// A window that goes fullscreen or into a tile right after a resize, or before it
// has followed it, floats again where it was put, however long that takes.
func TestResizeThenAway(t *testing.T) {
	fullscreen := [][]string{{"toggle-fullscreen"}}
	tile, back := [][]string{{"layout", "tile"}}, [][]string{{"tag", "2"}, {"view", "2"}}
	tests := []struct {
		name       string
		away, back [][]string // commands
		slow       bool
	}{
		{"fullscreen", fullscreen, fullscreen, false},
		{"tiled", tile, back, false},
		{"slow fullscreen", fullscreen, fullscreen, true},
		{"slow tiled", tile, back, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := startSession(t, config)
			c := s.connect()
			s.streamctl("view", "2")
			s.streamctl("layout", "floating")
			s.streamctl("view", "1")
			s.streamctl("layout", "floating")
			w := c.open(windowSpec{title: "a", rgb: red, w: 800, h: 500})
			s.expect("a", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
			resized := colours(
				probe{name: "top left", x: 345. / outputW, y: 215. / outputH, rgb: red},
				probe{name: "left of it", x: 330. / outputW, y: 0.5, rgb: black},
				probe{name: "bottom right", x: 1035. / outputW, y: 605. / outputH, rgb: red},
			)
			if tt.slow {
				w.stall()
			}
			c.altDrag(btnRight, 300, 160, 400, 260, outputW, outputH)
			if tt.slow {
				s.streamctl("mode", "normal") // the drag is over after these
				s.streamctl("mode", "normal")
			} else {
				s.expect("a is smaller", resized)
			}

			for _, cmd := range tt.away {
				s.streamctl(cmd...)
			}
			if tt.slow {
				w.resume()
			}
			s.expect("a fills the screen", colours(probe{name: "a", x: 0.01, y: 0.02, rgb: red}))
			if !tt.slow {
				time.Sleep(2200 * time.Millisecond) // swm takes a later size for the window's own
			}
			for _, cmd := range tt.back {
				s.streamctl(cmd...)
			}
			s.expect("a is back", resized)
		})
	}
}
