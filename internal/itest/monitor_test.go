//go:build headless

package itest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grunclepug/stream/internal/itest/proto"
)

// startTwoMonitors starts a session with two monitors side by side, left and
// right, and focuses the one named.
func startTwoMonitors(t *testing.T, focused string) (*session, *client) {
	t.Helper()
	s := startSessionOn(t, config, 2)
	c := s.connect()
	c.enableOutputs(left, right)
	s.pointAt(c, focused)
	return s, c
}

// pointAt moves the pointer onto an empty part of one of two monitors, which
// focuses it.
func (s *session) pointAt(c *client, name string) {
	s.t.Helper()
	x := outputW / 2
	if name == right {
		x += outputW
	}
	s.pointAcross(c, name, x, outputH-10, 2)
}

// pointAcross moves the pointer to a point across several monitors, on the one
// named. It keeps moving, as a hand does: right after the monitors changed, swm
// takes motion for river's.
func (s *session) pointAcross(c *client, name string, x, y, monitors int) {
	s.t.Helper()
	moved := false
	s.expectState("focus on "+name, func(st wmState) error {
		if moved && st.output(name).Focused {
			return nil
		}
		moved = true
		x ^= 1
		c.movePointer(x, y, monitors*outputW, outputH)
		s.streamctl("mode", "normal") // motion over nothing starts no manage sequence
		return fmt.Errorf("%s is not focused", name)
	})
}

func (s *session) expectFocusedOutput(name string) {
	s.t.Helper()
	s.expectState("focus on "+name, func(st wmState) error {
		for _, o := range st.Outputs {
			if o.Focused != (o.Name == name) {
				return fmt.Errorf("%s: focused is %v", o.Name, o.Focused)
			}
		}
		return nil
	})
}

// expectOutputs waits until swm has exactly the outputs named.
func (s *session) expectOutputs(names ...string) {
	s.t.Helper()
	s.expectState("outputs", func(st wmState) error {
		var got []string
		for _, o := range st.Outputs {
			got = append(got, o.Name)
		}
		if !slices.Equal(got, names) {
			return fmt.Errorf("outputs %v, want %v", got, names)
		}
		return nil
	})
}

// A floating window on a monitor that is unplugged comes along to the other
// monitor instead of staying where the monitor was, on no screen.
func TestUnplugFloatingWindow(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	c.open(windowSpec{title: "float", rgb: red, w: 300, h: 200, fixed: true})
	s.expect("window centred on the right monitor", colours(probe{name: "float", x: 0.75, y: 0.5, rgb: red}))

	c.enableOutputs(left)
	s.expectOutputs(left)
	s.expect("window centred on the left monitor", colours(probe{name: "float", x: 0.5, y: 0.5, rgb: red}))
}

// Monitors can move in the layout, as when the one to their left is unplugged.
// Their floating windows move along.
func TestMonitorMovesWithFloatingWindow(t *testing.T) {
	// Left to itself, river puts HEADLESS-1 to the right of HEADLESS-2.
	s := startSessionOn(t, config, 2)
	c := s.connect()
	s.expectOutputs(right, left)
	if !strings.Contains(s.state(), `"name":"HEADLESS-1","focused":true`) {
		s.streamctl("focus-mon", "next")
	}
	s.expectFocusedOutput(left)
	c.open(windowSpec{title: "float", rgb: red, w: 300, h: 200, fixed: true})
	s.expect("window on the monitor's place at first", colours(probe{name: "float", x: 0.75, y: 0.5, rgb: red}))

	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expect("window on the monitor's new place", colours(probe{name: "float", x: 0.25, y: 0.5, rgb: red}))
}

// A fullscreen window on a monitor that is unplugged covers the other one.
func TestUnplugFullscreenWindow(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	c.openWindow("full", red)
	s.expect("window on the right monitor", colours(probe{name: "full", x: 0.75, y: 0.5, rgb: red}))
	s.streamctl("toggle-fullscreen")
	s.expect("window fullscreen", colours(probe{name: "full", x: 0.75, y: 0, rgb: red}))

	c.enableOutputs(left)
	s.expectOutputs(left)
	s.expect("window fullscreen on the left monitor", colours(
		probe{name: "corner", x: 0, y: 0, rgb: red},
		probe{name: "middle", x: 0.5, y: 0.5, rgb: red},
	))
}

// Unplugging the focused monitor while it's empty gives the keyboard to a
// window on the other one.
func TestUnplugEmptyFocusedMonitor(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	kb := c.watchKeyboard()
	w := c.openWindow("a", red)
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })
	s.streamctl("focus-mon", "next")
	c.await("window kept the keyboard", func() bool { return !kb.focus.IsSet() })

	c.enableOutputs(left)
	s.expectOutputs(left)
	c.await("nothing has the keyboard after unplugging", func() bool { return kb.focus == w.surface })
}

// A monitor that comes back doesn't take the focus, whatever was focused when
// swm last started.
func TestReplugKeepsFocus(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	s.stopSwm()
	s.startSwm()
	s.expectFocusedOutput(right)

	s.pointAt(c, left)
	kb := c.watchKeyboard()
	w := c.openWindow("a", red)
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })
	c.enableOutputs(left)
	s.expectOutputs(left)
	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expectFocusedOutput(left)
}

// Every monitor goes away and comes back on a VT switch. The focused window,
// and with it the one monocle shows, stays the same, on its own monitor.
func TestMonitorsComeBack(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	s.expect("a on the right monitor", colours(probe{name: "a", x: 0.75, y: 0.5, rgb: red}))
	c.openWindow("b", green)
	s.expect("b next to it", colours(probe{name: "b", x: 0.6, y: 0.5, rgb: green}))
	s.streamctl("focus", "next")
	s.streamctl("layout", "monocle")
	s.expect("a covers b", colours(probe{name: "a", x: 0.6, y: 0.5, rgb: red}))

	c.enableOutputs()
	s.expectOutputs()
	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expectFocusedOutput(right)
	s.expect("a still covers b", colours(probe{name: "a", x: 0.6, y: 0.5, rgb: red}))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })

	// A command must not find the window on one monitor and the focus on the
	// other: zoom put it on both, and swm crashed once it closed.
	s.streamctl("zoom")
	a.close()
	s.expect("b shows once a is closed", colours(probe{name: "b", x: 0.6, y: 0.5, rgb: green}))
	s.streamctl("view", "2")
	s.expectState("swm still runs", shownTags(right, 2))
}

// A window sent to a monitor that shows one window at a time is the one shown
// there, and the one focused when the focus follows it.
func TestSendToMonocle(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	c.openWindow("a", red)
	s.streamctl("layout", "monocle")
	s.expect("a on the right monitor", colours(probe{name: "a", x: 0.75, y: 0.5, rgb: red}))
	s.pointAt(c, left)
	c.openWindow("b", green)
	s.expect("b on the left monitor", colours(probe{name: "b", x: 0.25, y: 0.5, rgb: green}))

	s.streamctl("tag-mon", "next")
	s.expect("b covers a", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))
	s.streamctl("focus-mon", "next")
	s.expectState("b focused", func(st wmState) error {
		if got := st.output(right).Title; got != "b" {
			return fmt.Errorf("%q is focused", got)
		}
		return nil
	})
}

// A tiled window sent to a monitor with the floating layout shows there, not
// where it was tiled.
func TestSendToFloatingLayout(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	s.streamctl("layout", "floating")
	s.pointAt(c, left)
	c.openWindow("a", red)
	s.expect("a on the left monitor", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))

	s.streamctl("tag-mon", "next")
	s.expect("a on the right monitor", colours(
		probe{name: "left monitor", x: 0.25, y: 0.5, rgb: black},
		probe{name: "a", x: 0.75, y: 0.5, rgb: red},
	))
}

// A scratchpad that is put away stays away when its monitor is unplugged, and
// can be called up on the other one.
func TestUnplugHiddenScratchpad(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	c.open(windowSpec{title: "scratch", appID: "foot-scratch", rgb: red})
	s.expect("scratchpad on the right monitor", colours(probe{name: "scratch", x: 0.75, y: 0.5, rgb: red}))
	s.streamctl("scratchpad", "term")
	s.expect("scratchpad put away", colours(probe{name: "scratch", x: 0.75, y: 0.5, rgb: black}))

	c.enableOutputs(left)
	s.expectOutputs(left)
	s.expectState("scratchpad still away", occupied(left))
	s.streamctl("scratchpad", "term")
	s.expect("scratchpad on the left monitor", colours(probe{name: "scratch", x: 0.5, y: 0.5, rgb: red}))
}

// A window that opens while no monitor is there shows, with the keyboard, once
// one is.
func TestOpenWithoutMonitor(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	s.streamctl("view", "3")
	c.enableOutputs()
	s.expectOutputs()
	w := c.openWindow("a", red)

	c.enableOutputs(left)
	s.expect("window shows", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	c.await("window did not get the keyboard", func() bool { return kb.focus == w.surface })
	s.expectState("window on the shown tag", occupied(left, 3))
}

// A key that sends a window to the other monitor while the mouse drags it ends
// the drag: the window goes there and stays.
func TestSendWhileDragging(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	c.open(windowSpec{title: "float", rgb: red, w: 300, h: 200})
	s.streamctl("toggle-float")
	s.expect("window on the left monitor", colours(probe{name: "float", x: 0.25, y: 0.5, rgb: red}))

	c.movePointer(outputW/2, outputH/2, 2*outputW, outputH)
	c.altPress(btnLeft)
	s.streamctl("tag-mon", "next")
	s.expect("window on the right monitor", colours(probe{name: "float", x: 0.75, y: 0.5, rgb: red}))
	c.altRelease(btnLeft)
	s.streamctl("mode", "normal") // the release has been handled once this is answered
	s.expect("window still there", colours(probe{name: "float", x: 0.75, y: 0.5, rgb: red}))
}

// The focused floating window is on top after a monitor is unplugged, whether
// it was on that monitor or not.
func TestUnplugKeepsFocusedOnTop(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
	s.expect("a on the left monitor", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
	s.streamctl("focus-mon", "next")
	c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	s.expect("b on the right monitor", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))

	c.enableOutputs(right)
	s.expectOutputs(right)
	s.expectState("b focused", focusedTitle(right, "b"))
	s.expect("b on top", colours(probe{name: "b", x: 0.5, y: 0.5, rgb: green}))

	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expect("a back on the left monitor", colours(
		probe{name: "a", x: 0.25, y: 0.5, rgb: red},
		probe{name: "b", x: 0.75, y: 0.5, rgb: green},
	))
	c.enableOutputs(left)
	s.expectOutputs(left)
	s.expectState("b still focused", focusedTitle(left, "b"))
	s.expect("b on top", colours(probe{name: "b", x: 0.5, y: 0.5, rgb: green}))
}

// A floating window sent to another monitor lands on top of the floating ones
// there, since it's the one focused next.
func TestSendToFloatingWindows(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
	s.expect("a on the left monitor", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
	s.streamctl("focus-mon", "next")
	c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	s.expect("b on the right monitor", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))

	s.streamctl("focus-mon", "next")
	s.streamctl("tag-mon", "next")
	s.streamctl("focus-mon", "next")
	s.expectState("a focused", focusedTitle(right, "a"))
	s.expect("a on top", colours(probe{name: "a", x: 0.75, y: 0.5, rgb: red}))
}

// The focused floating window is also on top when only its monitor comes back
// after both were gone, as after a VT switch.
func TestReturnKeepsFocusedOnTop(t *testing.T) {
	for _, tt := range []struct {
		back, gone string
		x          float64 // the middle of back
	}{{left, right, 0.25}, {right, left, 0.75}} {
		t.Run(tt.back, func(t *testing.T) {
			s, c := startTwoMonitors(t, tt.back)
			c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
			s.expect("a", colours(probe{name: "a", x: tt.x, y: 0.5, rgb: red}))
			s.streamctl("focus-mon", "next")
			for _, title := range []string{"b", "c"} {
				c.open(windowSpec{title: title, rgb: green, w: 300, h: 200, fixed: true})
				s.expectState(title+" on the other monitor", focusedTitle(tt.gone, title))
			}
			s.streamctl("focus-mon", "next")
			s.expectState("a focused", focusedTitle(tt.back, "a"))

			c.enableOutputs()
			s.expectOutputs()
			c.enableOutputs(tt.back)
			s.expectOutputs(tt.back)
			s.expectState("a still focused", focusedTitle(tt.back, "a"))
			s.expect("a on top", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
		})
	}
}

// The same goes for a focused window whose own monitor is the one missing after
// swm restarts. It keeps its place, relative to the monitor.
func TestRestartKeepsFocusedOnTop(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	c.open(windowSpec{title: "a", rgb: red, w: 1272, h: 712, fixed: true})
	s.expect("a on the left monitor", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
	s.streamctl("focus-mon", "next")
	c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	s.expect("b on the right monitor", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))

	c.enableOutputs()
	s.expectOutputs()
	s.stopSwm()
	s.startSwm()
	c.enableOutputs(left)
	s.expectOutputs(left)
	s.expectState("b focused", focusedTitle(left, "b"))
	s.expect("b on top, in the middle", colours(
		probe{name: "b", x: 0.5, y: 0.5, rgb: green},
		probe{name: "a left of it", x: 0.35, y: 0.5, rgb: red},
		probe{name: "a right of it", x: 0.65, y: 0.5, rgb: red},
	))
}

// Also when the monitor it starts with is one it never saw.
func TestRestartOnNewMonitor(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	c.open(windowSpec{title: "a", rgb: red, w: 300, h: 200, fixed: true})
	s.expect("a on the left monitor", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
	s.streamctl("focus-mon", "next")
	c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	s.expect("b on the right monitor", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))
	s.pointAt(c, left)
	s.expectState("a focused", focusedTitle(left, "a"))

	s.stopSwm()
	s.renameOutputs(map[string]string{left: "DP-1", right: "DP-2"})
	c.enableOutputs(left)
	s.startSwm()
	s.expectOutputs(left)
	s.expectState("a still focused", focusedTitle(left, "a"))
	s.expect("a on top", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
}

// renameOutputs changes the monitors' names in the state swm saved.
func (s *session) renameOutputs(names map[string]string) {
	s.t.Helper()
	file := filepath.Join(s.runtime, "stream-"+s.display+".state.json")
	data, err := os.ReadFile(file)
	if err != nil {
		s.t.Fatal(err)
	}
	for from, to := range names {
		data = bytes.ReplaceAll(data, []byte(from), []byte(to))
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// Switching from one monitor to another in one go, as when a laptop is docked,
// brings the windows onto the tag the new one shows.
func TestSwapMonitors(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	s.streamctl("view", "3")
	s.expectState("right shows tag 3", shownTags(right, 3))
	c.enableOutputs(left)
	s.expectOutputs(left)
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	s.expect("a on the left monitor", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))

	c.enableOutputs(right)
	s.expectOutputs(right)
	s.expectState("a on the shown tag", occupied(right, 3))
	s.expect("a shows", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
}

// When only one of the monitors comes back, or swm restarts meanwhile, the
// windows of the missing one go behind the ones that are at home there.
func TestOneMonitorComesBack(t *testing.T) {
	tests := []struct {
		back, gone string
		backX      float64 // the middle of back, and of gone
		goneX      float64
		restart    bool
	}{
		{left, right, 0.25, 0.75, false},
		{left, right, 0.25, 0.75, true},
		{right, left, 0.75, 0.25, false},
		{right, left, 0.75, 0.25, true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s restart=%v", tt.back, tt.restart), func(t *testing.T) {
			s, c := startTwoMonitors(t, tt.gone)
			c.openWindow("b", green)
			s.expect("b on the monitor that goes", colours(probe{name: "b", x: tt.goneX, y: 0.5, rgb: green}))
			s.streamctl("focus-mon", "next")
			c.openWindow("a", red)
			s.expect("a on the one that comes back", colours(probe{name: "a", x: tt.backX, y: 0.5, rgb: red}))

			c.enableOutputs()
			s.expectOutputs()
			if tt.restart {
				s.stopSwm()
				s.startSwm()
			}
			c.enableOutputs(tt.back)
			s.expectOutputs(tt.back)
			s.expect("a is still the master", colours(
				probe{name: "a", x: 0.25, y: 0.5, rgb: red},
				probe{name: "b", x: 0.8, y: 0.5, rgb: green},
			))
			s.expectState("a focused", focusedTitle(tt.back, "a"))
		})
	}
}

// focusTitle moves the focus to the window titled title on the only monitor.
func (s *session) focusTitle(title string) {
	s.t.Helper()
	for range 10 {
		if strings.Contains(s.state(), fmt.Sprintf(`"title":%q`, title)) {
			return
		}
		s.streamctl("focus", "next")
	}
	s.t.Fatalf("no window %s to focus", title)
}

// Windows go back to a monitor that was unplugged and returns, to the tags, the
// order and the place they had there, also if swm restarts meanwhile. Those the
// user put somewhere else since stay there.
func TestReplugSendsWindowsBack(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%v", restart), func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			open := func(spec windowSpec) *window {
				t.Helper()
				w := c.open(spec)
				c.await(spec.title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
				return w
			}
			open(windowSpec{title: "stays", rgb: blue})
			s.streamctl("tag", "4")
			open(windowSpec{title: "hidden", rgb: blue})
			s.streamctl("tag", "5")
			b := open(windowSpec{title: "b", rgb: green})
			a := open(windowSpec{title: "a", rgb: red})
			open(windowSpec{title: "f", rgb: blue, w: 100, h: 100, fixed: true})
			// To the bottom right corner, where the bar of a smaller monitor could be.
			c.altDrag(btnLeft, outputW+outputW/2, outputH/2, 2*outputW-60, outputH-60, 2*outputW, outputH)
			there := colours(
				probe{name: "left monitor", x: 0.25, y: 0.5, rgb: black},
				probe{name: "a", x: 0.625, y: 0.5, rgb: red},
				probe{name: "b", x: 0.875, y: 0.5, rgb: green},
				probe{name: "f", x: 0.975, y: 0.92, rgb: blue},
			)
			s.expect("windows on the right monitor", there)
			s.streamctl("focus", "next")
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })

			c.enableOutputs(left)
			s.expectOutputs(left)
			s.expectState("all on the shown tag", occupied(left, 1))
			// What happens to a window here doesn't change its place there.
			c.altDrag(btnLeft, outputW-60, outputH-60, 200, 200, outputW, outputH)
			s.expect("f moved", colours(probe{name: "f", x: 200.0 / outputW, y: 200.0 / outputH, rgb: blue}))
			s.focusTitle("stays")
			s.streamctl("tag", "2")
			s.focusTitle("b")
			c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
			if restart {
				s.stopSwm()
				s.startSwm()
				s.expectState("b still focused", focusedTitle(left, "b"))
			}

			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			s.expect("windows back on the right monitor", there)
			s.expectState("the hidden one on its tag", occupied(right, 1, 5))
			s.expectState("the one the user moved where it was put", occupied(left, 2))
			s.expectFocusedOutput(right)
			c.await("b lost the keyboard on the way", func() bool { return kb.focus == b.surface })
		})
	}
}

// Monitors that drop out one at a time, and return one at a time, leave
// everything as it was too.
func TestMonitorsDropOutInTurn(t *testing.T) {
	for _, first := range []string{left, right} {
		t.Run(first+" returns first", func(t *testing.T) {
			s, c := startTwoMonitors(t, left)
			c.openWindow("a", red)
			s.expect("a", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
			s.streamctl("focus-mon", "next")
			s.streamctl("view", "3")
			c.openWindow("b", green)
			s.expect("b", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))

			c.enableOutputs(left)
			s.expectOutputs(left)
			c.enableOutputs()
			s.expectOutputs()
			c.enableOutputs(first)
			s.expectOutputs(first)
			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			s.expect("each on its own monitor", colours(
				probe{name: "a", x: 0.25, y: 0.5, rgb: red},
				probe{name: "b", x: 0.75, y: 0.5, rgb: green},
			))
			s.expectState("b on its tag", occupied(right, 3))
			s.expectState("b focused", focusedTitle(right, "b"))
			s.expectFocusedOutput(right)
		})
	}
}

// The same while a window is fullscreen on one of them. It gets the keyboard as
// long as it covers the other one, and the one that had it gets it back.
func TestReplugWithFullscreen(t *testing.T) {
	tests := []struct {
		name    string
		gone    [][]string // the monitors that are left, one step after another
		focused string     // the monitor with the focus
	}{
		{"right one, typing on the left", [][]string{{left}}, left},
		{"left one, typing on the left", [][]string{{right}}, left},
		{"right one, typing on the right", [][]string{{left}}, right},
		{"left one, typing on the right", [][]string{{right}}, right},
		{"right one first", [][]string{{left}, {}}, left},
		{"left one first", [][]string{{right}, {}}, left},
		{"right one back first", [][]string{{left}, {}, {right}}, left},
		{"left one back first", [][]string{{right}, {}, {left}}, left},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			f := c.openWindow("f", green)
			c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
			s.streamctl("toggle-fullscreen")
			s.expect("f fullscreen", covers("f", green, 0.5, 1))
			s.pointAt(c, left)
			a := c.openWindow("a", red)
			c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
			typing := a
			if tt.focused == right {
				s.streamctl("focus-mon", "next")
				c.await("f did not get the keyboard back", func() bool { return kb.focus == f.surface })
				typing = f
			}

			for _, names := range tt.gone {
				c.enableOutputs(names...)
				s.expectOutputs(names...)
				if len(names) > 0 {
					s.expect("f covers the monitor", covers("f", green, 0, 1))
					c.await("f did not get the keyboard along with it", func() bool { return kb.focus == f.surface })
				}
			}
			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			s.expect("f back on the right", covers("f", green, 0.5, 1))
			s.expect("a back on the left", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
			s.expectFocusedOutput(tt.focused)
			c.await("the keyboard is not where it was", func() bool { return kb.focus == typing.surface })
		})
	}
}

// With a fullscreen window on both, the one that has the keyboard keeps it and
// covers the other one while they share a monitor.
func TestReplugBothFullscreen(t *testing.T) {
	for i := range 8 {
		focused, stays, both := []string{left, right}[i&1], []string{left, right}[i>>1&1], i&4 != 0
		t.Run(fmt.Sprintf("typing on %s, left with %s, both gone first %v", focused, stays, both), func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			open := func(title string, rgb uint32) *window {
				w := c.openWindow(title, rgb)
				c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
				s.streamctl("toggle-fullscreen")
				return w
			}
			typing, show := open("b", green), covers("b", green, 0, 1)
			s.streamctl("focus-mon", "next")
			a := open("a", red)
			if focused == left {
				typing, show = a, covers("a", red, 0, 1)
			} else {
				s.streamctl("focus-mon", "next")
			}
			apart := func() {
				t.Helper()
				s.expect("a on the left", covers("a", red, 0, 0.5))
				s.expect("b on the right", covers("b", green, 0.5, 1))
				s.expectFocusedOutput(focused)
				c.await("the keyboard is not where it was", func() bool { return kb.focus == typing.surface })
			}
			apart()
			if both {
				c.enableOutputs()
				s.expectOutputs()
			}
			c.enableOutputs(stays)
			s.expectOutputs(stays)
			s.expect("the one with the keyboard shows", show)
			c.await("it lost the keyboard", func() bool { return kb.focus == typing.surface })
			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			apart()
		})
	}
}

// A fullscreen window that comes from an unplugged monitor with the keyboard
// keeps it when it leaves fullscreen.
func TestUnplugThenLeaveFullscreen(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	kb := c.watchKeyboard()
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	s.streamctl("focus-mon", "next")
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	s.streamctl("toggle-fullscreen")
	c.enableOutputs(left)
	s.expectOutputs(left)
	s.expect("a covers the left monitor", covers("a", red, 0, 1))
	s.streamctl("toggle-fullscreen")
	s.expect("a next to b", colours(probe{name: "b", x: 0.25, y: 0.5, rgb: green}, probe{name: "a", x: 0.75, y: 0.5, rgb: red}))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
}

// river moves the pointer off a monitor that is unplugged, also when the other
// one takes its place. The window it ends up over doesn't take the focus: the
// user didn't move it there.
func TestUnplugUnderPointer(t *testing.T) {
	for name, x := range map[string]int32{"stays": outputW, "moves over": 0} {
		t.Run("the other one "+name, func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			open := func(title string, rgb uint32) *window {
				w := c.openWindow(title, rgb)
				c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
				return w
			}
			b := open("b", green)
			open("master", blue)
			s.pointAt(c, left)
			open("a", red)
			c.movePointer(outputW/2, outputH/4, 2*outputW, outputH)
			s.streamctl("mode", "normal")

			c.placeOutputs(map[string]int32{right: x})
			s.expectOutputs(right)
			s.expect("a below b", colours(probe{name: "b", x: 0.75, y: 0.25, rgb: green}, probe{name: "a", x: 0.75, y: 0.75, rgb: red}))
			time.Sleep(400 * time.Millisecond) // river moves the pointer afterwards
			s.streamctl("mode", "normal")
			s.expectState("a still focused", focusedTitle(right, "a"))

			// Moving it onto another window still focuses that.
			c.movePointer(outputW/4, outputH/2, outputW, outputH)
			s.streamctl("mode", "normal")
			c.movePointer(3*outputW/4, outputH/4, outputW, outputH)
			c.await("hovering b did not focus it", func() bool { return kb.focus == b.surface })
		})
	}
}

// It doesn't with the next command either, however much later that comes.
func TestUnplugUnderStillPointer(t *testing.T) {
	s := startSessionOn(t, config, 3)
	c := s.connect()
	kb := c.watchKeyboard()
	c.enableOutputs(left, right, "HEADLESS-3")
	s.expectOutputs(left, right, "HEADLESS-3")
	s.pointAcross(c, "HEADLESS-3", 5*outputW/2, outputH/2, 3)
	b := c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	s.pointAcross(c, right, 2*outputW-5, outputH/2, 3)
	s.streamctl("focus-mon", "prev")
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })

	c.enableOutputs(left, "HEADLESS-3") // the pointer goes onto b
	time.Sleep(450 * time.Millisecond)
	for range 2 {
		s.streamctl("mode", "normal")
	}
	s.expectFocusedOutput(left)
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
}

// The window a monitor that returns had focused last is on top there, whatever
// was used while its windows were on the other one.
func TestReplugKeepsFocusedOnTop(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	kb := c.watchKeyboard()
	open := func(spec windowSpec) {
		t.Helper()
		w := c.open(spec)
		c.await(spec.title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
	}
	open(windowSpec{title: "a", rgb: red, w: 600, h: 400, fixed: true})
	open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	s.streamctl("focus-mon", "next")
	open(windowSpec{title: "c", rgb: blue})
	c.enableOutputs(left)
	s.expectOutputs(left)
	s.focusTitle("a") // raises it
	s.focusTitle("c")

	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.streamctl("focus-mon", "next")
	s.expectState("b focused", focusedTitle(right, "b"))
	s.expect("b on top", colours(probe{name: "b", x: 0.75, y: 0.5, rgb: green}))
}

// A window that opens behind a fullscreen one from an unplugged monitor is next
// when that goes home, else the one that had the keyboard first.
func TestReplugThenNext(t *testing.T) {
	for _, tt := range []struct {
		name                      string
		opens, restart, meanwhile bool
	}{
		{name: "none opens"},
		{name: "none opens, restart", restart: true},
		{name: "one opens", opens: true},
		{name: "one opens, restart", opens: true, restart: true},
		{name: "one opens during a restart", opens: true, restart: true, meanwhile: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			f := c.openWindow("f", green)
			c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
			s.streamctl("toggle-fullscreen")
			s.pointAt(c, left)
			next := c.openWindow("a", red)
			c.await("a did not get the keyboard", func() bool { return kb.focus == next.surface })
			c.enableOutputs(left)
			s.expectOutputs(left)
			s.expect("f covers a", covers("f", green, 0, 1))
			if tt.meanwhile {
				s.stopSwm()
			}
			if tt.opens {
				next = c.openWindow("b", blue)
			}
			if tt.restart && !tt.meanwhile {
				c.await("b did not open", func() bool { return next.curW > 0 })
				s.stopSwm()
			}
			if tt.restart {
				s.startSwm()
			}
			c.await("b did not open", func() bool { return next.curW > 0 })
			c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })

			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			s.expect("f back on the right", covers("f", green, 0.5, 1))
			c.await("the next one did not get the keyboard", func() bool { return kb.focus == next.surface })
		})
	}
}

// A window that was used while its monitor was unplugged gets the keyboard back
// there from a fullscreen one, also if the monitor returns while swm restarts.
func TestReplugGivesKeyboardBack(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			open := func(title string, rgb uint32) *window {
				t.Helper()
				w := c.openWindow(title, rgb)
				c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
				return w
			}
			a := open("a", red)
			open("b", blue)
			s.streamctl("focus-mon", "next")
			f := open("f", green)
			c.enableOutputs(left)
			s.expectOutputs(left)
			s.focusTitle("a")
			f.askFullscreen("")
			s.expect("f covers a", covers("f", green, 0, 1))
			c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })

			if restart {
				s.stopSwm()
			}
			c.enableOutputs(left, right)
			if restart {
				s.startSwm()
			}
			s.expectOutputs(left, right)
			s.expect("f covers the left monitor", covers("f", green, 0, 0.5))
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
			s.expectFocusedOutput(right)
		})
	}
}

// The keyboard also finds its way back past fullscreen windows of both monitors,
// which show while they share one.
func TestReplugPastFullscreen(t *testing.T) {
	s, c := startTwoMonitors(t, right)
	kb := c.watchKeyboard()
	open := func(title string, rgb uint32) *window {
		t.Helper()
		w := c.openWindow(title, rgb)
		c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
		return w
	}
	open("f", green)
	s.streamctl("toggle-fullscreen")
	s.streamctl("view", "2")
	s.streamctl("focus-mon", "next")
	open("g", blue)
	s.streamctl("toggle-fullscreen")
	s.streamctl("view", "3")
	a := open("a", red)

	for _, names := range [][]string{{left}, {}, {right}, {left, right}} {
		c.enableOutputs(names...)
		s.expectOutputs(names...)
	}
	s.expect("a back on the left", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}, probe{name: "right", x: 0.75, y: 0.5, rgb: black}))
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
}

// Nor does a window that waited behind a fullscreen one on a hidden tag, and
// needn't any more, come before the one with the keyboard.
func TestReplugPastClosedFullscreen(t *testing.T) {
	s, c := startTwoMonitors(t, left)
	kb := c.watchKeyboard()
	open := func(title string, rgb uint32) *window {
		t.Helper()
		w := c.openWindow(title, rgb)
		c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
		return w
	}
	open("g", blue)
	s.streamctl("toggle-fullscreen")
	s.streamctl("view", "2")
	s.streamctl("focus-mon", "next")
	f := open("f", blue)
	s.streamctl("toggle-fullscreen")
	b := c.openWindow("b", green)
	c.await("b did not open", func() bool { return b.curW > 0 })
	s.streamctl("view", "2")
	f.close()
	a := open("a", red)

	for _, names := range [][]string{{right}, {left}, {left, right}} {
		c.enableOutputs(names...)
		s.expectOutputs(names...)
	}
	s.expect("a back on the right", colours(probe{name: "a", x: 0.75, y: 0.5, rgb: red}, probe{name: "left", x: 0.25, y: 0.5, rgb: black}))
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
}

// Of two fullscreen windows, the one that showed still does when their monitor
// returns, also if that went while swm restarted.
func TestReplugTwoFullscreen(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			s, c := startTwoMonitors(t, right)
			kb := c.watchKeyboard()
			open := func(title string, rgb uint32) *window {
				t.Helper()
				w := c.openWindow(title, rgb)
				c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
				return w
			}
			f := open("f", green)
			behind := open("behind", blue)
			s.streamctl("focus", "next")
			c.await("f did not get the keyboard back", func() bool { return kb.focus == f.surface })
			s.streamctl("toggle-fullscreen")
			behind.askFullscreen("")
			s.streamctl("focus-mon", "next")
			a := open("a", red)
			s.expect("f shows", covers("f", green, 0.5, 1))

			if restart {
				s.stopSwm()
			}
			c.enableOutputs(left)
			if restart {
				s.startSwm()
			}
			s.expectOutputs(left)
			s.expect("f covers a", covers("f", green, 0, 1))
			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			s.expect("f shows again", covers("f", green, 0.5, 1))
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
		})
	}
}

// The keyboard goes back to where it was too if the fullscreen window that took it
// closes or ends fullscreen while the monitors return, and swm restarts or all of
// them were gone, as on a VT switch, or both.
func TestReplugAndEndFullscreen(t *testing.T) {
	ends := map[string]func(w *window){"closed": (*window).close, "left": (*window).leaveFullscreen}
	for name, end := range ends {
		for i := range 6 {
			stays, vt, restart := []string{left, right}[i%2], i >= 2, i < 2 || i >= 4
			t.Run(fmt.Sprintf("%s, with %s, VT switch %v, restart %v", name, stays, vt, restart), func(t *testing.T) {
				s, c := startTwoMonitors(t, right)
				kb := c.watchKeyboard()
				f := c.openWindow("f", green)
				c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
				s.streamctl("toggle-fullscreen")
				s.streamctl("focus-mon", "next")
				a := c.openWindow("a", red)
				c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
				c.enableOutputs(stays)
				s.expectOutputs(stays)
				c.await("f did not get the keyboard along with the screen", func() bool { return kb.focus == f.surface })

				if vt {
					c.enableOutputs()
					s.expectOutputs()
					end(f)
					if restart {
						s.streamctl("mode", "normal") // swm has seen it once this is answered
						s.stopSwm()
						s.startSwm()
					}
					c.enableOutputs(left, right)
				} else {
					s.stopSwm()
					c.enableOutputs(left, right)
					end(f)
					s.startSwm()
				}
				s.expectOutputs(left, right)
				c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
				onRight := probe{name: "f's border", x: 0.5, y: 0.5, dx: border / 2, rgb: cyan}
				if f.gone {
					onRight = probe{name: "right monitor", x: 0.75, y: 0.5, rgb: black}
				}
				s.expect("a tiled", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}, onRight))
				s.expectFocusedOutput(left)
			})
		}
	}
}

// It also does if another fullscreen window came and went in between, also if that
// one went while swm restarted.
func TestReplugAfterSecondFullscreen(t *testing.T) {
	ends := map[string]func(w *window){"closed": (*window).close, "left": (*window).leaveFullscreen}
	for name, end := range ends {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, restart %v", name, restart), func(t *testing.T) {
				s, c := startTwoMonitors(t, right)
				kb := c.watchKeyboard()
				f := c.openWindow("f", green)
				c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
				s.streamctl("toggle-fullscreen")
				s.streamctl("focus-mon", "next")
				a := c.openWindow("a", red)
				c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
				c.enableOutputs(left)
				s.expectOutputs(left)
				c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
				g := c.open(windowSpec{title: "g", rgb: blue, fullscreen: afterBuffer})
				s.expect("g covers f", covers("g", blue, 0, 1))
				c.await("g did not get the keyboard", func() bool { return kb.focus == g.surface })
				if restart {
					s.stopSwm()
				}
				end(g)
				if restart {
					s.startSwm()
				}
				s.expect("f shows again", covers("f", green, 0, 1))
				c.await("f did not get the keyboard back", func() bool { return kb.focus == f.surface })

				c.enableOutputs(left, right)
				s.expectOutputs(left, right)
				c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
			})
		}
	}
}

// startTwoCovering starts a session where f is fullscreen on the right monitor, and
// has the keyboard, and the left one was unplugged with g and a on it. a had the
// keyboard there, and g asked for fullscreen since, behind f.
func startTwoCovering(t *testing.T) (s *session, c *client, kb *keyboard, f, g, a *window) {
	t.Helper()
	s, c = startTwoMonitors(t, right)
	kb = c.watchKeyboard()
	open := func(title string, rgb uint32) *window {
		t.Helper()
		w := c.openWindow(title, rgb)
		c.await(title+" did not get the keyboard", func() bool { return kb.focus == w.surface })
		return w
	}
	f = open("f", green)
	s.streamctl("toggle-fullscreen")
	s.streamctl("focus-mon", "next")
	g = open("g", blue)
	a = open("a", red)
	c.enableOutputs(right)
	s.expectOutputs(right)
	c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
	g.askFullscreen("")
	s.streamctl("mode", "normal")
	return s, c, kb, f, g, a
}

// The window gets the keyboard back too if the fullscreen one that has it closes
// while the one that covers it on its own monitor leaves fullscreen, with the
// monitors gone or swm restarting.
func TestReplugAndEndTwoFullscreen(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			s, c, kb, f, g, a := startTwoCovering(t)
			if restart {
				s.stopSwm()
			} else {
				c.enableOutputs()
				s.expectOutputs()
			}
			f.close()
			g.leaveFullscreen()
			c.enableOutputs(left, right)
			if restart {
				s.startSwm()
			}
			s.expectOutputs(left, right)
			c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
			s.expectFocusedOutput(left)
		})
	}
}

// But it doesn't if the focus is on an empty monitor by then: that stays there, and
// new windows open there.
func TestEndFullscreenOnOtherMonitor(t *testing.T) {
	s, c, kb, f, g, _ := startTwoCovering(t)
	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expect("g covers a", covers("g", blue, 0, 0.5))
	s.expect("f on the right", covers("f", green, 0.5, 1))
	c.await("f lost the keyboard", func() bool { return kb.focus == f.surface })

	s.stopSwm()
	f.close()
	s.startSwm()
	s.expectFocusedOutput(right)
	g.leaveFullscreen()
	s.expect("a shows", colours(probe{name: "a", x: 0.125, y: 0.5, rgb: red}))
	s.streamctl("mode", "normal")
	s.expectFocusedOutput(right)
	n := c.openWindow("n", green)
	s.expect("n opens on the right", colours(probe{name: "n", x: 0.75, y: 0.5, rgb: green}))
	c.await("n did not get the keyboard", func() bool { return kb.focus == n.surface })
}

// startBehindFullscreen starts a session with two monitors where f is fullscreen
// on the right one and the left one, with the window a that had the keyboard, was
// unplugged since. f opens fullscreen itself if asks says so.
func startBehindFullscreen(t *testing.T, asks askTime) (s *session, c *client, kb *keyboard, a, f *window) {
	t.Helper()
	s, c = startTwoMonitors(t, right)
	kb = c.watchKeyboard()
	f = c.open(windowSpec{title: "f", rgb: green, fullscreen: asks})
	c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
	if asks == never {
		s.streamctl("toggle-fullscreen")
	}
	s.expect("f fullscreen", covers("f", green, 0.5, 1))
	s.streamctl("focus-mon", "next")
	a = c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	c.enableOutputs(right)
	s.expectOutputs(right)
	c.await("f did not get the keyboard along with the screen", func() bool { return kb.focus == f.surface })
	return s, c, kb, a, f
}

// A game started over that fullscreen window is what the user is at now: it keeps
// the keyboard when the monitor returns, whatever happens in between. Closing it
// gives the keyboard to the window before it on its monitor, as always.
func TestReplugKeepsStartedGame(t *testing.T) {
	for _, tt := range []struct {
		name    string
		asks    askTime // later, once it has been open for a while, if never
		restart bool
		between [][]string // the monitors that are there, one step after another
	}{
		{name: "asks at once", asks: atOnce},
		{name: "asks before it shows", asks: beforeBuffer},
		{name: "asks when it shows", asks: afterBuffer},
		{name: "asks later", asks: never},
		{name: "restart", asks: atOnce, restart: true},
		{name: "VT switch", asks: atOnce, between: [][]string{{}}},
		{name: "other monitor", asks: atOnce, between: [][]string{{left}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c, kb, a, f := startBehindFullscreen(t, never)
			g := c.open(windowSpec{title: "g", rgb: blue, fullscreen: tt.asks})
			if tt.asks == never {
				time.Sleep(openWait)
				g.askFullscreen("")
			}
			s.expect("g covers f", covers("g", blue, 0, 1))
			c.await("g did not get the keyboard", func() bool { return kb.focus == g.surface })
			if tt.restart {
				s.stopSwm()
				s.startSwm()
			}
			for _, names := range tt.between {
				c.enableOutputs(names...)
				s.expectOutputs(names...)
			}

			c.enableOutputs(left, right)
			s.expectOutputs(left, right)
			s.expect("a back on the left", colours(probe{name: "a", x: 0.25, y: 0.5, rgb: red}))
			s.expect("g still on the right", covers("g", blue, 0.5, 1))
			s.streamctl("mode", "normal")
			s.expectFocusedOutput(right)
			c.await("g lost the keyboard", func() bool { return kb.focus == g.surface })

			g.close()
			s.expect("f shows again", covers("f", green, 0.5, 1))
			c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
			s.streamctl("focus-mon", "next")
			c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
		})
	}
}

// So does a launcher that opened fullscreen, once the game started from it closed.
func TestReplugKeepsStartedLauncher(t *testing.T) {
	s, c, kb, _, _ := startBehindFullscreen(t, never)
	g := c.open(windowSpec{title: "g", rgb: blue, fullscreen: atOnce})
	c.await("g did not get the keyboard", func() bool { return kb.focus == g.surface })
	h := c.open(windowSpec{title: "h", rgb: red, fullscreen: atOnce})
	c.await("h did not get the keyboard", func() bool { return kb.focus == h.surface })
	h.close()
	c.await("g did not get the keyboard back", func() bool { return kb.focus == g.surface })

	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expect("g still on the right", covers("g", blue, 0.5, 1))
	s.streamctl("mode", "normal")
	s.expectFocusedOutput(right)
	c.await("g lost the keyboard", func() bool { return kb.focus == g.surface })
}

// A game that was there before the monitor went away gives the keyboard back, like
// any other fullscreen window, also if it asks for fullscreen again.
func TestReplugPastEarlierGame(t *testing.T) {
	s, c, kb, a, f := startBehindFullscreen(t, atOnce)
	f.askFullscreen("")
	s.streamctl("mode", "normal")
	c.enableOutputs(left, right)
	s.expectOutputs(left, right)
	s.expect("f back on the right", covers("f", green, 0.5, 1))
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
	s.expectFocusedOutput(left)
}

// What happens to fullscreen windows while no monitor is there, or while swm restarts,
// counts as if it had happened before the monitor returned.
func TestReplugAndEndStartedGame(t *testing.T) {
	type windows struct{ a, f, launcher, g, n *window }
	for _, tt := range []struct {
		name     string
		launcher bool    // g was started from it, both fullscreen
		asks     askTime // when g asks for fullscreen
		before   func(w *windows)
		then     func(c *client, w *windows)
		want     string // the window that has the keyboard
	}{
		{name: "leaves", asks: atOnce, want: "a", then: func(c *client, w *windows) { w.g.leaveFullscreen() }},
		{name: "leaves, the older one closed before", asks: atOnce, want: "a",
			before: func(w *windows) { w.f.close() },
			then:   func(c *client, w *windows) { w.g.leaveFullscreen() }},
		{name: "leaves, another one opens", asks: atOnce, want: "n", then: func(c *client, w *windows) {
			w.g.leaveFullscreen()
			w.n = c.open(windowSpec{title: "n", rgb: magenta, fullscreen: atOnce})
		}},
		{name: "closes", asks: atOnce, want: "a", then: func(c *client, w *windows) { w.g.close() }},
		{name: "closes, back to the launcher", asks: atOnce, launcher: true, want: "launcher",
			then: func(c *client, w *windows) { w.g.close() }},
		{name: "enters", asks: never, want: "g", then: func(c *client, w *windows) { w.g.askFullscreen("") }},
	} {
		for _, gap := range []string{"no gap", "VT switch", "restart"} {
			t.Run(tt.name+", "+gap, func(t *testing.T) {
				s, c, kb, a, f := startBehindFullscreen(t, never)
				w := &windows{a: a, f: f}
				if tt.launcher {
					w.launcher = c.open(windowSpec{title: "launcher", rgb: magenta, fullscreen: atOnce})
					c.await("the launcher did not get the keyboard", func() bool { return kb.focus == w.launcher.surface })
				}
				w.g = c.open(windowSpec{title: "g", rgb: blue, fullscreen: tt.asks})
				if tt.asks == never {
					c.await("g did not open", func() bool { return w.g.curW > 0 })
				} else {
					c.await("g did not get the keyboard", func() bool { return kb.focus == w.g.surface })
				}
				if tt.before != nil {
					tt.before(w)
					s.streamctl("mode", "normal")
				}
				switch gap {
				case "no gap":
					tt.then(c, w)
					s.streamctl("mode", "normal") // swm has seen it once this is answered
					s.streamctl("mode", "normal")
				case "VT switch":
					c.enableOutputs()
					s.expectOutputs()
					tt.then(c, w)
				case "restart":
					s.stopSwm()
					tt.then(c, w)
				}
				c.enableOutputs(left, right)
				if gap == "restart" {
					s.startSwm()
				}
				s.expectOutputs(left, right)

				want := map[string]*window{"a": w.a, "launcher": w.launcher, "g": w.g, "n": w.n}[tt.want]
				c.await(tt.want+" did not get the keyboard", func() bool { return kb.focus == want.surface })
				s.streamctl("mode", "normal")
				time.Sleep(100 * time.Millisecond)
				c.await(tt.want+" did not keep the keyboard", func() bool { return kb.focus == want.surface })
			})
		}
	}
}

// If it asks for the monitor that returned, it goes there, and the keyboard with it.
func TestReplugStartedGameNamesMonitor(t *testing.T) {
	s, c, kb, _, _ := startBehindFullscreen(t, never)
	g := c.openWindow("g", blue)
	c.await("g did not open", func() bool { return g.curW > 0 })
	s.streamctl("mode", "normal") // swm has seen it once this is answered
	s.stopSwm()
	var gone proto.WlOutput
	c.do(func() { gone = c.wlOutputs[left] })
	c.enableOutputs(left, right)
	c.await("the left monitor did not return", func() bool { return c.wlOutputs[left] != gone })
	g.askFullscreen(left)
	s.startSwm()
	s.expectOutputs(left, right)
	s.expect("g covers the left monitor", covers("g", blue, 0, 0.5))
	c.await("g did not get the keyboard", func() bool { return kb.focus == g.surface })
}

// A game that goes back to a tag that isn't shown when its own monitor returns can't
// keep the keyboard.
func TestReplugHidesStartedGame(t *testing.T) {
	const first = "HEADLESS-3" // as river lists them, so this one takes in a's window
	s := startSessionOn(t, config+"rule -title g monitor "+right+" tag 2\n", 3)
	c := s.connect()
	c.enableOutputs(left, right, first)
	s.expectOutputs(left, right, first)
	kb := c.watchKeyboard()
	s.pointAcross(c, first, 5*outputW/2, outputH-10, 3)
	f := c.openWindow("f", green)
	c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
	s.streamctl("toggle-fullscreen")
	s.pointAcross(c, left, outputW/2, outputH-10, 3)
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })

	c.enableOutputs(right, first)
	s.expectOutputs(right, first)
	c.await("f did not get the keyboard", func() bool { return kb.focus == f.surface })
	g := c.open(windowSpec{title: "g", rgb: blue, fullscreen: atOnce})
	s.expectState("g on its hidden tag", occupied(right, 2))
	c.enableOutputs(first)
	s.expectOutputs(first)
	f.close()
	c.await("g did not get the keyboard", func() bool { return kb.focus == g.surface })

	c.enableOutputs(left, right, first)
	s.expectOutputs(left, right, first)
	s.expectState("g back on its hidden tag", occupied(right, 2))
	c.await("a did not get the keyboard back", func() bool { return kb.focus == a.surface })
}
