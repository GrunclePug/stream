//go:build headless

package itest

import (
	"fmt"
	"image"
	"strings"
	"testing"
)

const (
	red     = 0xff0000
	green   = 0x00ff00
	blue    = 0x0000ff
	black   = 0x000000 // no window
	magenta = 0xff00ff // focused border
	cyan    = 0x00ffff // unfocused border
	border  = 4
)

const config = `border-width 4
border-focused #ff00ff
border-unfocused #00ffff
gap 0
mfact 0.5
layout tile
`

// probe is a point on the screen, as a share of its width and height, with
// the colour expected there.
type probe struct {
	name string
	x, y float64 // 0..1 of the output
	dx   int     // pixels added to x, to land on a border
	rgb  uint32
}

// colours checks every probe against a screenshot.
func colours(probes ...probe) func(image.Image) error {
	return func(img image.Image) error {
		b := img.Bounds()
		var bad []string
		for _, p := range probes {
			x := b.Min.X + int(p.x*float64(b.Dx())) + p.dx
			y := b.Min.Y + int(p.y*float64(b.Dy()))
			x = min(max(x, b.Min.X), b.Max.X-1)
			got := rgbAt(img, x, y)
			if !near(got, p.rgb) {
				bad = append(bad, fmt.Sprintf("%s at %d,%d is #%06x, want #%06x", p.name, x, y, got, p.rgb))
			}
		}
		if bad != nil {
			return fmt.Errorf("%s", strings.Join(bad, "; "))
		}
		return nil
	}
}

func rgbAt(img image.Image, x, y int) uint32 {
	r, g, b, _ := img.At(x, y).RGBA()
	return (r>>8)<<16 | (g>>8)<<8 | b>>8
}

// near allows for a little rounding in the renderer.
func near(a, b uint32) bool {
	for shift := 0; shift < 24; shift += 8 {
		d := int(a>>shift&0xff) - int(b>>shift&0xff)
		if d < -2 || d > 2 {
			return false
		}
	}
	return true
}

func TestTiling(t *testing.T) {
	s := startSession(t, config)
	c := s.connect()

	// One window fills the output, focused.
	c.openWindow("a", red)
	img := s.expect("one window", colours(
		probe{name: "window a", x: 0.5, y: 0.5, rgb: red},
		probe{name: "left border", x: 0, y: 0.5, dx: border / 2, rgb: magenta},
	))
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	t.Logf("output %dx%d", w, h)

	// A second window takes the master area, on the left, and focus.
	c.openWindow("b", green)
	s.expect("two windows tiled", colours(
		probe{name: "master b", x: 0.25, y: 0.5, rgb: green},
		probe{name: "stack a", x: 0.75, y: 0.5, rgb: red},
		probe{name: "master border", x: 0, y: 0.5, dx: border / 2, rgb: magenta},
		probe{name: "stack border", x: 1, y: 0.5, dx: -border / 2, rgb: cyan},
	))
	if err := waitFor(func() error {
		if st := s.state(); !strings.Contains(st, `"title":"b"`) {
			return fmt.Errorf("streamctl watch: focused window is not b: %s", st)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}

	// Mod+Return on the master window zooms the next one into its place.
	c.altKey(keyReturn)
	s.expect("Alt+Return zooms", colours(
		probe{name: "master a", x: 0.25, y: 0.5, rgb: red},
		probe{name: "stack b", x: 0.75, y: 0.5, rgb: green},
	))

	masterFocused := colours(
		probe{name: "master border", x: 0, y: 0.5, dx: border / 2, rgb: magenta},
		probe{name: "stack border", x: 1, y: 0.5, dx: -border / 2, rgb: cyan},
	)
	stackFocused := colours(
		probe{name: "master border", x: 0, y: 0.5, dx: border / 2, rgb: cyan},
		probe{name: "stack border", x: 1, y: 0.5, dx: -border / 2, rgb: magenta},
	)

	// Hovering focuses the window under the pointer.
	c.movePointer(w/4, h/2, w, h)
	s.expect("hover focuses the master window", masterFocused)
	c.movePointer(3*w/4, h/2, w, h)
	s.expect("hover focuses the stack window", stackFocused)

	// Mod+k moves focus back to the master window.
	c.altKey(keyK)
	s.expect("Alt+k focuses the master window", masterFocused)

	// Clicking focuses the window under the still pointer.
	c.click()
	s.expect("click focuses the stack window", stackFocused)

	// Back to the master window for what follows.
	c.altKey(keyK)
	s.expect("Alt+k focuses the master window again", masterFocused)

	// streamctl drives the same commands: monocle shows only the focused
	// window, over the whole output.
	s.streamctl("layout", "monocle")
	s.expect("monocle", colours(
		probe{name: "left", x: 0.25, y: 0.5, rgb: red},
		probe{name: "right", x: 0.75, y: 0.5, rgb: red},
	))

	// An empty tag shows neither window.
	s.streamctl("view", "2")
	s.expect("empty tag", func(img image.Image) error {
		for _, x := range []float64{0.25, 0.5, 0.75} {
			p := rgbAt(img, int(x*float64(w)), h/2)
			if near(p, red) || near(p, green) {
				return fmt.Errorf("a window shows at %.2f: #%06x", x, p)
			}
		}
		return nil
	})

	s.streamctl("view", "1")
	s.streamctl("layout", "tile")
	s.expect("back to tag 1, tiled", colours(
		probe{name: "master a", x: 0.25, y: 0.5, rgb: red},
		probe{name: "stack b", x: 0.75, y: 0.5, rgb: green},
	))
}
