package wm

import (
	"context"
	"testing"
	"time"

	"github.com/grunclepug/stream/internal/layout"
	"github.com/grunclepug/stream/internal/proto"
)

func TestOffSize(t *testing.T) {
	tests := []struct {
		name string
		w    Window
		want bool
	}{
		{"took the proposed size", Window{width: 800, height: 600, resized: true, proposed: true, proposedW: 800, proposedH: 600}, false},
		{"resized itself", Window{width: 854, height: 480, resized: true, proposed: true, proposedW: 800, proposedH: 600}, true},
		{"unchanged since last checked", Window{width: 854, height: 480, proposed: true, proposedW: 800, proposedH: 600}, false},
		{"nothing proposed yet", Window{width: 854, height: 480, resized: true}, false},
		{"already asked out of this size", Window{width: 854, height: 480, resized: true, proposed: true, proposedW: 800, proposedH: 600, refusedW: 854, refusedH: 480}, false},
		{"another size than the refused one", Window{width: 640, height: 480, resized: true, proposed: true, proposedW: 800, proposedH: 600, refusedW: 854, refusedH: 480}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.w.offSize(); got != tt.want {
				t.Errorf("offSize() = %v, want %v", got, tt.want)
			}
		})
	}
}

// A window that is slow to follow a resize from the top left keeps its bottom
// right corner in place. One that changes size by itself later keeps its top
// left corner, as in dwm.
func TestResizeAnchor(t *testing.T) {
	tests := []struct {
		name  string
		since time.Duration
		want  layout.Rect
	}{
		{"slow", time.Second, layout.Rect{X: 0, Y: 50, W: 500, H: 350}},
		{"by itself", time.Minute, layout.Rect{X: 100, Y: 100, W: 500, H: 350}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &Window{
				width: 400, height: 300, float: layout.Rect{X: 100, Y: 100, W: 400, H: 300},
				dragged:   proto.RiverWindowV1EdgesTop | proto.RiverWindowV1EdgesLeft,
				resizeEnd: time.Now().Add(-tt.since),
			}
			w.HandleRiverWindowV1Dimensions(context.Background(), 500, 350)
			if got := w.box(); got != tt.want {
				t.Errorf("at %v, want %v", got, tt.want)
			}
		})
	}
}
