//go:build headless

package itest

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/grunclepug/stream/internal/itest/proto"
)

// covers checks that a fullscreen window filled with rgb covers the monitor
// from share x0 to share x1 of the screenshot's width.
func covers(name string, rgb uint32, x0, x1 float64) func(image.Image) error {
	return colours(
		probe{name: name + "'s left edge", x: x0, y: 0.5, rgb: rgb},
		probe{name: name + "'s middle", x: (x0 + x1) / 2, y: 0.5, rgb: rgb},
		probe{name: name + "'s right edge", x: x1, y: 0.5, dx: -1, rgb: rgb},
	)
}

// startFullscreen starts a session with one window, a, that is fullscreen.
func startFullscreen(t *testing.T, cfg string) (*session, *client, *keyboard, *window) {
	t.Helper()
	s := startSession(t, cfg)
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.streamctl("toggle-fullscreen")
	s.expect("a fullscreen", covers("a", red, 0, 1))
	return s, c, kb, a
}

// A window that asks for fullscreen itself, as a game started from a fullscreen
// launcher does, shows over another fullscreen window, with the keyboard.
func TestFullscreenOverFullscreen(t *testing.T) {
	for name, asks := range map[string]askTime{"at once": atOnce, "when it shows": afterBuffer} {
		t.Run(name, func(t *testing.T) {
			s, c, kb, a := startFullscreen(t, config)
			b := c.open(windowSpec{title: "b", rgb: green, fullscreen: asks})
			s.expect("b covers a", covers("b", green, 0, 1))
			c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
			s.stopSwm()
			s.startSwm()
			c.await("b did not get the keyboard back", func() bool { return kb.focus == b.surface })
			s.expect("b covers a after a restart", covers("b", green, 0, 1))

			b.close()
			s.expect("a shows again", covers("a", red, 0, 1))
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
		})
	}
}

// A window that opens behind a fullscreen one can't be seen, so it doesn't get
// the keyboard until the other leaves fullscreen or closes.
func TestOpenBehindFullscreen(t *testing.T) {
	ends := map[string]func(s *session, a *window){
		"toggled": func(s *session, a *window) { s.streamctl("toggle-fullscreen") },
		"left":    func(s *session, a *window) { a.leaveFullscreen() },
		"closed":  func(s *session, a *window) { a.close() },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			s, c, kb, a := startFullscreen(t, config)
			b := c.openWindow("b", green)
			c.await("b did not open", func() bool { return b.curW > 0 })
			s.expectState("a still focused", focusedTitle(left, "a"))
			s.streamctl("mode", "normal")
			c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
			s.expect("a still covers all", covers("a", red, 0, 1))

			// Using a, and looking at another tag, doesn't change what is next.
			c.movePointer(outputW/2, outputH/2, outputW, outputH)
			c.click()
			s.streamctl("view", "2")
			s.streamctl("view", "1")
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })

			end(s, a)
			c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
			s.expect("b is the master", colours(probe{name: "b", x: 0.25, y: 0.5, rgb: green}))
		})
	}
}

// A window that was there before isn't next, even if it was used on another tag
// in between: the fullscreen window keeps the keyboard.
func TestLeaveFullscreenKeepsKeyboard(t *testing.T) {
	for name, show := range map[string]string{"again": "view", "as well": "toggle-view"} {
		t.Run(name, func(t *testing.T) {
			s := startSession(t, config)
			c := s.connect()
			kb := c.watchKeyboard()
			b := c.openWindow("b", green)
			c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
			s.streamctl("toggle-tag", "2")
			a := c.openWindow("a", red)
			c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
			s.streamctl("toggle-fullscreen")
			s.streamctl("view", "2")
			c.await("b did not get the keyboard back", func() bool { return kb.focus == b.surface })

			s.streamctl(show, "1")
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
			s.streamctl("toggle-fullscreen")
			s.expect("a not fullscreen", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))
			c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
		})
	}
}

// A window behind a fullscreen one is still next after swm restarts.
func TestBehindFullscreenRestart(t *testing.T) {
	s, c, kb, a := startFullscreen(t, config)
	b := c.openWindow("b", green)
	c.await("b did not open", func() bool { return b.curW > 0 })
	s.stopSwm()
	s.startSwm()
	s.streamctl("mode", "normal")
	s.expect("a still covers all", covers("a", red, 0, 1))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
	s.streamctl("toggle-fullscreen")
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
}

// So it is with one that was there before, which had the keyboard first and gets
// it after that one, also if the monitor goes instead, as on a VT switch, or
// fullscreen ends in the meantime.
func TestBehindFullscreenInTurn(t *testing.T) {
	for i := range 8 {
		opens, vt, ends := i&1 != 0, i&2 != 0, i&4 != 0
		t.Run(fmt.Sprintf("another opens %v, VT switch %v, fullscreen ends %v", opens, vt, ends), func(t *testing.T) {
			s := startSession(t, config)
			c := s.connect()
			kb := c.watchKeyboard()
			has := func(w *window) {
				t.Helper()
				c.await(w.title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
			}
			b := c.openWindow("b", green)
			has(b)
			a := c.openWindow("a", red)
			has(a)
			s.streamctl("focus", "next")
			has(b)
			a.askFullscreen("")
			s.expect("a fullscreen", covers("a", red, 0, 1))
			has(a)
			next := b
			if opens {
				next = c.openWindow("d", blue)
				c.await("d did not open", func() bool { return next.curW > 0 })
			}

			if vt {
				c.enableOutputs()
				s.expectOutputs()
			} else {
				s.stopSwm()
			}
			if ends {
				a.leaveFullscreen()
			}
			if vt {
				c.enableOutputs(left)
				s.expectOutputs(left)
			} else {
				s.startSwm()
			}
			if !ends {
				s.streamctl("mode", "normal")
				s.expect("a still fullscreen", covers("a", red, 0, 1))
				has(a)
				a.leaveFullscreen()
			}
			has(next)
			if opens {
				next.close()
				has(b)
			}
		})
	}
}

// A window that goes fullscreen by itself gets the keyboard along with the
// screen, and gives it back.
func TestFullscreenTakesKeyboard(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })

	b.askFullscreen("")
	s.expect("b fullscreen", covers("b", green, 0, 1))
	c.await("b did not get the keyboard along with the screen", func() bool { return kb.focus == b.surface })
	b.leaveFullscreen()
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
}

// So does the one that gave it up, when it goes fullscreen in turn.
func TestFullscreenInTurn(t *testing.T) {
	s, c, kb, a := startFullscreen(t, config)
	a.leaveFullscreen()
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	a.askFullscreen("")
	s.expect("a covers b", covers("a", red, 0, 1))
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	b.askFullscreen("")
	s.expect("b covers a", covers("b", green, 0, 1))
	c.await("b did not get the keyboard back", func() bool { return kb.focus == b.surface })

	s.stopSwm()
	s.startSwm()
	s.streamctl("mode", "normal")
	s.expect("b still covers a", covers("b", green, 0, 1))
	c.await("b lost the keyboard", func() bool { return kb.focus == b.surface })
	b.leaveFullscreen()
	s.expect("a shows again", covers("a", red, 0, 1))
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
}

// The window that opened behind a fullscreen one is also on top once that ends
// on a monitor the user isn't on.
func TestLeaveFullscreenOnOtherMonitor(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.streamctl("toggle-float")
	s.streamctl("toggle-fullscreen")
	s.expect("a fullscreen", covers("a", red, 0.5, 1))
	b := c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	c.await("b did not open", func() bool { return b.curW > 0 })
	s.pointAt(c, right)
	c.click()
	s.pointAt(c, left)

	a.leaveFullscreen()
	s.expect("b above a", colours(
		probe{name: "b", x: 0.75, y: 0.5, rgb: green},
		probe{name: "a", x: 0.75, y: 0.25, rgb: red},
	))
	s.streamctl("focus-mon", "next")
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
}

// scratchpads defines two that start nothing, so the test opens their windows.
// Without a binding of its own, a config has to define the default ones.
const scratchpads = `bind Mod+1 view 1
scratchpad one one true
scratchpad two two true
`

// Calling a scratchpad ends fullscreen, so it can be seen, whether it was open
// already or not. One that opens without being called waits like other windows.
func TestScratchpadEndsFullscreen(t *testing.T) {
	s, c, kb, a := startFullscreen(t, config+scratchpads)
	two := c.open(windowSpec{title: "two", appID: "two", rgb: green})
	c.await("two did not open", func() bool { return two.curW > 0 })
	s.streamctl("mode", "normal")
	s.expect("a still covers all", covers("a", red, 0, 1))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })

	s.streamctl("scratchpad", "one")
	s.expect("a covers all until the scratchpad opens", covers("a", red, 0, 1))
	one := c.open(windowSpec{title: "one", appID: "one", rgb: blue})
	s.expect("one over a", colours(
		probe{name: "one", x: 0.5, y: 0.5, rgb: blue},
		probe{name: "a's border", x: 0, y: 0.5, dx: border / 2, rgb: cyan},
	))
	c.await("one did not get the keyboard", func() bool { return kb.focus == one.surface })

	// two shows on the tag, but behind a: calling it brings it up.
	s.streamctl("scratchpad", "one")
	s.streamctl("scratchpad", "two")
	s.expect("two put away", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("scratchpad", "two")
	s.expect("two over a", colours(probe{name: "two", x: 0.5, y: 0.5, rgb: green}))
	a.askFullscreen("")
	s.expect("a covers two", covers("a", red, 0, 1))
	s.streamctl("scratchpad", "two")
	s.expect("two over a again", colours(probe{name: "two", x: 0.5, y: 0.5, rgb: green}))
	c.await("two did not get the keyboard", func() bool { return kb.focus == two.surface })
}

// A scratchpad that opens over two fullscreen windows ends up above both of
// them, also when they float where it opens.
func TestScratchpadOverTwoFullscreen(t *testing.T) {
	s := startSession(t, config+scratchpads)
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.streamctl("toggle-float")
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	s.streamctl("toggle-float")
	a.askFullscreen("")
	s.expect("a fullscreen", covers("a", red, 0, 1))
	b.askFullscreen("")
	c.await("b did not go fullscreen", func() bool { return b.curW == outputW })

	s.streamctl("scratchpad", "one")
	one := c.open(windowSpec{title: "one", appID: "one", rgb: blue, w: 300, h: 200, fixed: true})
	s.expect("one above the others", colours(probe{name: "one", x: 0.5, y: 0.5, rgb: blue}))
	c.await("one did not get the keyboard", func() bool { return kb.focus == one.surface })
}

// A dialog of the fullscreen window needs an answer, so it ends fullscreen. One
// of another window waits.
func TestDialogEndsFullscreen(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	other := c.openWindow("other", green)
	c.await("other did not get the keyboard", func() bool { return kb.focus == other.surface })
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.streamctl("toggle-fullscreen")
	s.expect("a fullscreen", covers("a", red, 0, 1))

	d := c.open(windowSpec{title: "d", rgb: blue, w: 300, h: 200, fixed: true, parent: other})
	c.await("d did not open", func() bool { return d.curW > 0 })
	s.streamctl("mode", "normal")
	s.expect("a still covers all", covers("a", red, 0, 1))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })

	e := c.open(windowSpec{title: "e", rgb: blue, w: 300, h: 200, fixed: true, parent: a})
	s.expect("e over a", colours(
		probe{name: "e", x: 0.25, y: 0.5, rgb: blue},
		probe{name: "a's border", x: 0, y: 0.5, dx: border / 2, rgb: cyan},
	))
	c.await("e did not get the keyboard", func() bool { return kb.focus == e.surface })
}

// So does one that opens together with its window asking for fullscreen, as may
// happen while swm restarts or no monitor is there.
func TestDialogWithFullscreenRequest(t *testing.T) {
	for _, vt := range []bool{false, true} {
		t.Run(fmt.Sprintf("VT switch %v", vt), func(t *testing.T) {
			s := startSession(t, config)
			c := s.connect()
			kb := c.watchKeyboard()
			a := c.openWindow("a", red)
			c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
			if vt {
				c.enableOutputs()
				s.expectOutputs()
			} else {
				s.stopSwm()
			}
			a.askFullscreen("")
			d := c.open(windowSpec{title: "d", rgb: blue, w: 300, h: 200, parent: a})
			if vt {
				c.enableOutputs(left)
				s.expectOutputs(left)
			} else {
				s.startSwm()
			}
			c.await("the dialog did not get the keyboard", func() bool { return kb.focus == d.surface })
			s.expect("the dialog shows", colours(probe{name: "d", x: 0.5, y: 0.5, rgb: blue}))
		})
	}
}

// A window that waits behind a fullscreen one on another tag, both shown, still
// does after another view.
func TestBehindFullscreenOnOtherTag(t *testing.T) {
	s, c, kb, a := startFullscreen(t, config+"rule -title b tag 2\n")
	s.streamctl("toggle-view", "2")
	b := c.openWindow("b", green)
	c.await("b did not open", func() bool { return b.curW > 0 })
	s.streamctl("view", "3")
	s.streamctl("view", "prev")
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
	s.expect("a still covers b", covers("a", red, 0, 1))
	s.streamctl("toggle-fullscreen")
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
}

// An overlay, as a screenshot tool puts over the screen to select a part of it,
// isn't a window: it shows over a fullscreen window, gets the keyboard, and
// leaves the window fullscreen.
func TestOverlayOverFullscreen(t *testing.T) {
	s, c, kb, a := startFullscreen(t, config)
	l := c.openLayer(proto.ZwlrLayerShellV1LayerOverlay, proto.ZwlrLayerSurfaceV1KeyboardInteractivityExclusive)
	c.await("overlay did not get the keyboard", func() bool { return kb.focus == l.surface })
	s.expect("overlay over a, still fullscreen", colours(
		probe{name: "overlay", x: 0.5, y: 0.5, rgb: blue},
		probe{name: "a's left edge", x: 0, y: 0.5, rgb: red},
	))
	l.close()
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
	s.expect("a still fullscreen", covers("a", red, 0, 1))
}

// A program can name the monitor to go fullscreen on. Its window moves there,
// with the focus if it had it, and stays there afterwards.
func TestFullscreenOnNamedMonitor(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	s.streamctl("focus-mon", "next")
	s.streamctl("view", "3")
	s.streamctl("focus-mon", "next")
	kb := c.watchKeyboard()
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.expect("a next to b", colours(
		probe{name: "a", x: 0.125, y: 0.5, rgb: red},
		probe{name: "b", x: 0.375, y: 0.5, rgb: green},
	))

	time.Sleep(openWait)
	b.askFullscreen(right)
	s.expect("b covers the right monitor", covers("b", green, 0.5, 1))
	s.expectState("b on the tag shown there", occupied(right, 3))
	s.expectFocusedOutput(left)
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
	b.leaveFullscreen()
	s.expect("b stays there", colours(
		probe{name: "b's border", x: 0.5, y: 0.5, dx: border / 2, rgb: cyan},
		probe{name: "b", x: 0.75, y: 0.5, rgb: green},
	))

	a.askFullscreen(right)
	s.expect("a covers the right monitor", covers("a", red, 0.5, 1))
	s.expectFocusedOutput(right)
	c.await("a lost the keyboard on the way", func() bool { return kb.focus == a.surface })
	a.askFullscreen(left)
	s.expect("a covers the left monitor", covers("a", red, 0, 0.5))
	s.expectFocusedOutput(left)
}

// The same after swm restarts, for windows it hasn't seen the size of since: ones
// that are fullscreen, or on a hidden tag.
func TestNamedMonitorAfterRestart(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	a := c.openWindow("a", red)
	s.expect("a", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
	s.streamctl("toggle-fullscreen")
	s.expect("a fullscreen", covers("a", red, 0, 0.5))
	s.stopSwm()
	s.startSwm()
	s.expect("a still fullscreen", covers("a", red, 0, 0.5))
	a.askFullscreen(right)
	s.expect("a covers the right monitor", covers("a", red, 0.5, 1))

	s.streamctl("view", "2")
	s.stopSwm()
	s.startSwm()
	a.askFullscreen(left)
	s.expect("a covers the left monitor", covers("a", red, 0, 0.5))

	s.stopSwm()
	a.askFullscreen(right) // it isn't just opening, although this swm hasn't seen it
	s.startSwm()
	s.expect("a covers the right monitor again", covers("a", red, 0.5, 1))
}

// A scratchpad that is put away stays away, whatever monitor it names.
func TestHiddenScratchpadAsksFullscreen(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	s.reload(config + scratchpads)
	one := c.open(windowSpec{title: "one", appID: "one", rgb: blue})
	s.expect("one", colours(probe{name: "one", x: 0.25, y: 0.5, rgb: blue}))
	s.streamctl("scratchpad", "one")
	s.expectState("one put away", occupied(left))

	time.Sleep(openWait)
	one.askFullscreen(right)
	s.streamctl("mode", "normal")
	s.expectState("one still put away", occupied(right))
	s.expect("nothing shows", colours(probe{name: "right monitor", x: 0.75, y: 0.5, rgb: black}))
	s.streamctl("scratchpad", "one")
	s.expect("one fullscreen where it's called", covers("one", blue, 0, 0.5))
}

// A window that is just opening opens where the user is, whatever monitor it
// names and whenever it does: games name the first one.
func TestOpenFullscreenWhereFocused(t *testing.T) {
	for name, asks := range map[string]askTime{"at once": atOnce, "before it shows": beforeBuffer, "when it shows": afterBuffer} {
		t.Run(name, func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			c.await("no monitor "+left, func() bool { return c.wlOutputs[left].IsSet() })
			a := c.open(windowSpec{title: "a", rgb: red, fullscreen: asks, monitor: left})
			s.expect("a covers the right monitor", covers("a", red, 0.5, 1))
			s.expectFocusedOutput(right)
			c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
		})
	}
}

// What a window asks for while no monitor is there happens once one is, also if swm
// restarts in between. The last thing it asked for counts.
func TestFullscreenRequestWithoutMonitor(t *testing.T) {
	for _, tt := range []struct {
		name       string
		opens      bool // a opens, fullscreen, while no monitor is there
		fullscreen bool // a is fullscreen before
		asks       []func(w *window)
		during     bool // the last request comes while swm restarts
		restarts   int
		want       bool // a is fullscreen in the end
	}{
		{name: "enters", asks: []func(*window){enter}, restarts: 1, want: true},
		{name: "enters, two restarts", asks: []func(*window){enter}, restarts: 2, want: true},
		{name: "leaves", fullscreen: true, asks: []func(*window){leave}, restarts: 1},
		{name: "opens", opens: true, restarts: 1, want: true},
		{name: "changes its mind", asks: []func(*window){enter, leave}, restarts: 1},
		{name: "changes its mind meanwhile", asks: []func(*window){enter, leave}, during: true, restarts: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := startSession(t, config)
			c := s.connect()
			kb := c.watchKeyboard()
			b := c.openWindow("b", green)
			c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
			var a *window
			if !tt.opens {
				a = c.openWindow("a", red)
				c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
			}
			if tt.fullscreen {
				s.streamctl("toggle-fullscreen")
				s.expect("a fullscreen", covers("a", red, 0, 1))
			}
			c.enableOutputs()
			s.expectOutputs()
			if tt.opens {
				a = c.open(windowSpec{title: "a", rgb: red, fullscreen: atOnce})
			}
			for i, ask := range tt.asks {
				if tt.during && i == len(tt.asks)-1 {
					break
				}
				ask(a)
				s.streamctl("mode", "normal") // swm has seen it once this is answered
			}
			for range tt.restarts {
				s.streamctl("mode", "normal")
				s.stopSwm()
				if tt.during {
					tt.asks[len(tt.asks)-1](a)
				}
				s.startSwm()
			}

			c.enableOutputs(left)
			s.expectOutputs(left)
			if tt.want {
				s.expect("a covers all", covers("a", red, 0, 1))
			} else {
				s.expect("a next to b", colours(
					probe{name: "a's border", x: 0, y: 0.5, dx: border / 2, rgb: magenta},
					probe{name: "a", x: 0.25, y: 0.5, rgb: red},
					probe{name: "b", x: 0.75, y: 0.5, rgb: green},
				))
			}
			c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
		})
	}
}

func enter(w *window) { w.askFullscreen("") }
func leave(w *window) { w.leaveFullscreen() }
