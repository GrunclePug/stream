//go:build headless

package itest

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// reload replaces swm's config and has swm read it.
func (s *session) reload(cfg string) {
	s.t.Helper()
	if err := os.WriteFile(s.cfg, []byte(cfg), 0o644); err != nil {
		s.t.Fatal(err)
	}
	s.streamctl("reload")
}

// layoutIs checks the layout in use on the left monitor.
func layoutIs(want string) func(wmState) error {
	return func(st wmState) error {
		if got := st.output(left).Layout; got != want {
			return fmt.Errorf("layout %s, want %s", got, want)
		}
		return nil
	}
}

// A reload applies a changed gap, master size, master count and layout wherever
// the user hasn't changed them, and leaves the rest.
func TestReloadLayoutValues(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	c.openWindow("b", green)
	s.expect("b", colours(probe{name: "b", x: 0.5, y: 0.5, rgb: green}))
	c.openWindow("a", red)
	s.expect("a and b", colours(
		probe{name: "a", x: 0.4, y: 0.5, rgb: red},
		probe{name: "b", x: 0.6, y: 0.5, rgb: green},
	))
	s.streamctl("view", "2")
	s.streamctl("layout", "monocle")
	s.streamctl("view", "1")

	changed := strings.NewReplacer("gap 0", "gap 40", "mfact 0.5", "mfact 0.7").Replace(config)
	s.reload(changed)
	s.expect("new gap and master size", colours(
		probe{name: "gap", x: 0.01, y: 0.5, rgb: black},
		probe{name: "a", x: 0.6, y: 0.5, rgb: red},
		probe{name: "b", x: 0.8, y: 0.5, rgb: green},
	))
	s.streamctl("mfact", "0.3")
	s.reload(strings.NewReplacer("mfact 0.7", "mfact 0.8", "layout tile", "layout floating").Replace(changed))
	s.expectState("new layout", layoutIs("floating"))
	s.streamctl("layout", "tile")
	s.expect("the user's master size", colours(
		probe{name: "a", x: 0.25, y: 0.5, rgb: red},
		probe{name: "b", x: 0.4, y: 0.5, rgb: green},
	))
	s.streamctl("view", "2")
	s.expectState("the user's layout", layoutIs("monocle"))
	s.streamctl("view", "3")
	s.expectState("the new layout on a tag not used yet", layoutIs("floating"))
}

// A scratchpad added to the config while its program is open is that window,
// which stays where it is until its key is pressed.
func TestReloadAdoptsScratchpad(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	c.open(windowSpec{title: "one", appID: "one", rgb: blue})
	s.expect("one", colours(probe{name: "one", x: 0.1, y: 0.5, rgb: blue}))
	s.reload(config + scratchpads)
	s.expect("one stays tiled", colours(probe{name: "one", x: 0.1, y: 0.5, rgb: blue}))
	s.streamctl("scratchpad", "one")
	s.expect("one put away", colours(probe{name: "one", x: 0.5, y: 0.5, rgb: black}))
	s.expectState("one on no tag", occupied(left))

	// Another name for it doesn't bring it back.
	s.reload(config + strings.ReplaceAll(scratchpads, "scratchpad one", "scratchpad uno"))
	s.expectState("one still on no tag", occupied(left))
	s.streamctl("scratchpad", "uno")
	s.expect("one floats", colours(
		probe{name: "one", x: 0.5, y: 0.5, rgb: blue},
		probe{name: "left of it", x: 0.1, y: 0.5, rgb: black},
	))
}

// A renamed scratchpad is still the same window, also when an older one has its
// app-id. One that is now another program takes that program's window.
func TestReloadChangedScratchpad(t *testing.T) {
	s := startSession(t, config+scratchpads)
	c := s.connect()
	first := c.open(windowSpec{title: "first", appID: "one", rgb: blue})
	s.expect("first", colours(probe{name: "first", x: 0.5, y: 0.5, rgb: blue}))
	c.open(windowSpec{title: "plain", appID: "one", rgb: green})
	s.expect("plain", colours(probe{name: "plain", x: 0.1, y: 0.5, rgb: green}))
	first.close()
	c.open(windowSpec{title: "one", appID: "one", rgb: red})
	s.expect("one", colours(probe{name: "one", x: 0.5, y: 0.5, rgb: red}))
	s.streamctl("scratchpad", "one")
	s.expect("one put away", colours(probe{name: "plain", x: 0.5, y: 0.5, rgb: green}))

	uno := strings.ReplaceAll(scratchpads, "scratchpad one", "scratchpad uno")
	s.reload(config + uno)
	s.streamctl("scratchpad", "uno")
	s.expect("one called by its new name", colours(
		probe{name: "one", x: 0.5, y: 0.5, rgb: red},
		probe{name: "plain", x: 0.1, y: 0.5, rgb: green},
	))

	c.open(windowSpec{title: "other", appID: "other", rgb: blue})
	s.expect("other", colours(probe{name: "other", x: 0.1, y: 0.5, rgb: blue}))
	s.reload(config + strings.ReplaceAll(uno, "uno one", "uno other"))
	s.streamctl("scratchpad", "uno")
	s.expect("other put away", colours(
		probe{name: "one", x: 0.5, y: 0.5, rgb: red},
		probe{name: "plain", x: 0.1, y: 0.5, rgb: green},
	))
}

// A new floating layout has the focused window on top, as the command does.
func TestReloadFloatingLayout(t *testing.T) {
	s := startSession(t, config+"layout monocle\n")
	c := s.connect()
	kb := c.watchKeyboard()
	a := c.openWindow("a", red)
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	b := c.openWindow("b", green)
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	s.streamctl("focus", "next")
	s.expect("a shows", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))

	s.reload(config + "layout floating\n")
	s.expectState("floating", layoutIs("floating"))
	s.expect("a on top", colours(probe{name: "a", x: 0.5, y: 0.5, rgb: red}))
	c.await("a lost the keyboard", func() bool { return kb.focus == a.surface })
}

// Where the layout was changed by hand, a new one restacks nothing.
func TestReloadKeepsStacking(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()
	kb := c.watchKeyboard()
	s.streamctl("layout", "floating")
	a := c.open(windowSpec{title: "a", rgb: red, w: 600, h: 400, fixed: true})
	c.await("a did not get the keyboard", func() bool { return kb.focus == a.surface })
	b := c.open(windowSpec{title: "b", rgb: green, w: 300, h: 200, fixed: true})
	c.await("b did not get the keyboard", func() bool { return kb.focus == b.surface })
	c.movePointer(outputW/2-250, outputH/2, outputW, outputH)
	c.await("hovering a did not focus it", func() bool { return kb.focus == a.surface })
	onTop := colours(probe{name: "b", x: 0.5, y: 0.5, rgb: green})
	s.expect("b still on top", onTop)

	s.reload(config + "layout monocle\n")
	s.streamctl("mode", "normal")
	s.expectState("still floating", layoutIs("floating"))
	s.expect("b on top after the reload", onTop)
}
