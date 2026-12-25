package wm

import (
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grunclepug/stream/internal/command"
	"github.com/grunclepug/stream/internal/config"
	"github.com/grunclepug/stream/internal/layout"
	"github.com/grunclepug/stream/internal/proto"
	"github.com/grunclepug/stream/internal/state"
)

func TestView(t *testing.T) {
	o := &Output{tagset: [2]uint32{1, 1}}
	steps := []struct {
		mask uint32
		want uint32
	}{
		{tagMask("3"), 1 << 2},
		{tagMask("3"), 1 << 2}, // already shown: nothing changes
		{tagMask("prev"), 1},
		{tagMask("prev"), 1 << 2},
		{tagMask("all"), allTags},
		{tagMask("prev"), 1 << 2},
	}
	for i, s := range steps {
		o.view(s.mask)
		if got := o.tags(); got != s.want {
			t.Errorf("step %d: tags = %#b, want %#b", i, got, s.want)
		}
	}
}

func TestSetLayout(t *testing.T) {
	o := &Output{tagset: [2]uint32{1, 1}}
	o.pertag[0].kinds = [2]layout.Kind{layout.Tile, layout.Tile}
	steps := []struct {
		name string
		want layout.Kind
	}{
		{"monocle", layout.Monocle},
		{"prev", layout.Tile},
		{"prev", layout.Monocle},
		{"monocle", layout.Monocle}, // already in use: stays
		{"floating", layout.Floating},
		{"prev", layout.Monocle},
		{"tile", layout.Tile},
		{"prev", layout.Monocle},
	}
	for i, s := range steps {
		o.setLayout(s.name)
		if got := o.params().Kind; got != s.want {
			t.Errorf("step %d (%s): layout = %s, want %s", i, s.name, got, s.want)
		}
	}
}

// TestPertag checks each tag keeps its own layout, and that with several
// tags shown the lowest one's applies.
func TestPertag(t *testing.T) {
	o := &Output{tagset: [2]uint32{1, 1}}
	for i := range o.pertag {
		o.pertag[i] = tagLayout{mfact: 0.55}
	}
	o.lay().mfact = 0.7
	o.view(tagMask("2"))
	if got := o.params().MFact; got != 0.55 {
		t.Errorf("tag 2 mfact = %v, want 0.55", got)
	}
	o.tagset[o.seltags] |= tagMask("1")
	if got := o.params().MFact; got != 0.7 {
		t.Errorf("tags 1+2 mfact = %v, want tag 1's 0.7", got)
	}
}

func TestNeighbour(t *testing.T) {
	a, b, c := &Window{}, &Window{}, &Window{}
	ws := []*Window{a, b, c}
	tests := []struct {
		w    *Window
		dir  string
		want *Window
	}{
		{a, "next", b},
		{c, "next", a},
		{a, "prev", c},
		{b, "prev", a},
		{&Window{}, "next", nil}, // not in the list: itself
	}
	for i, tt := range tests {
		want := tt.want
		if want == nil {
			want = tt.w
		}
		if got := neighbour(ws, tt.w, tt.dir); got != want {
			t.Errorf("case %d: wrong window", i)
		}
	}
}

func TestSetNMaster(t *testing.T) {
	o := &Output{tagset: [2]uint32{1, 1}}
	o.pertag[0].nmaster = 1
	add := func(n int, floating bool) {
		for range n {
			o.clients = append(o.clients, &Window{output: o, tags: 1, floating: floating})
		}
	}
	add(3, false)
	add(1, true) // floating windows aren't masters
	add(1, false)
	o.clients[4].tags = 2 // nor are windows on other tags

	steps := []struct {
		arg  string
		want int
	}{
		{"+1", 2},
		{"+1", 3},
		{"+1", 3}, // only three tiling windows
		{"5", 3},
		{"-1", 2},
		{"0", 0},
		{"-1", 0},
		{"3", 3},
	}
	for i, s := range steps {
		o.setNMaster(s.arg)
		if got := o.pertag[0].nmaster; got != s.want {
			t.Errorf("step %d (%s): nmaster = %d, want %d", i, s.arg, got, s.want)
		}
	}

	// Two windows close: the count is kept, but a change starts from the
	// one master on screen.
	o.clients = o.clients[2:]
	if o.pertag[0].nmaster != 3 {
		t.Errorf("nmaster = %d after windows closed, want 3 kept", o.pertag[0].nmaster)
	}
	o.setNMaster("-1")
	if got := o.pertag[0].nmaster; got != 0 {
		t.Errorf("nmaster = %d after -1 with one window, want 0", got)
	}
}

// Mod+l goes up to 95%, and Mod+h down to 5%, in the default steps.
func TestMFactSteps(t *testing.T) {
	wm := &WM{log: slog.New(slog.DiscardHandler)}
	o := &Output{wm: wm, tagset: [2]uint32{1, 1}}
	o.lay().mfact = 0.55
	s := &Seat{wm: wm, output: o}
	for _, tt := range []struct {
		step string
		want float64
	}{{"+0.05", 0.95}, {"-0.05", 0.05}} {
		for range 30 {
			wm.exec(s, command.Command{Name: "mfact", Args: []string{tt.step}}, nil)
		}
		if got := o.lay().mfact; math.Abs(got-tt.want) > 1e-6 {
			t.Errorf("steps of %s end at %v, want %v", tt.step, got, tt.want)
		}
	}
}

func TestRunLineErrors(t *testing.T) {
	wm := &WM{log: slog.New(slog.DiscardHandler), cfg: config.Default()}
	for line, want := range map[string]string{
		"mode nosuch":       "no mode named nosuch",
		"scratchpad nosuch": "no scratchpad named nosuch",
	} {
		if err := wm.runLine(line); err == nil || err.Error() != want {
			t.Errorf("runLine(%q) = %v, want %q", line, err, want)
		}
	}
}

// While the monitors come back from a VT switch, the focused window is on none
// of them. Commands leave it alone.
func TestExecParkedWindow(t *testing.T) {
	wm := &WM{log: slog.New(slog.DiscardHandler)}
	o := &Output{wm: wm, tagset: [2]uint32{1, 1}}
	o.lay().kinds[0] = layout.Tile
	w := &Window{wm: wm, tags: 1, parkedOn: "DP-1"}
	s := &Seat{wm: wm, output: o, focused: w}
	for _, c := range []string{"zoom", "tag"} {
		wm.exec(s, command.Command{Name: c, Args: []string{"2"}}, nil)
	}
	if len(o.clients) != 0 || w.tags != 1 {
		t.Errorf("monitor has %d windows, and the parked one is on tags %#b", len(o.clients), w.tags)
	}
}

func TestToggleTags(t *testing.T) {
	tests := []struct {
		tags  uint32
		arg   string
		shown uint32
		want  uint32
	}{
		{0b1, "3", 0b1, 0b101},
		{0b101, "3", 0b1, 0b1},
		{0b1, "all", 0b1, allTags},
		{allTags, "all", 0b100, 0b100}, // back to the shown tags
		{allTags, "all", 0b110, 0b110}, // several shown
		{0b10, "all", 0b100, allTags},  // on some tags: all of them
	}
	for _, tt := range tests {
		if got := toggleTags(tt.tags, tt.arg, tt.shown); got != tt.want {
			t.Errorf("toggleTags(%#b, %s, %#b) = %#b, want %#b", tt.tags, tt.arg, tt.shown, got, tt.want)
		}
	}
}

// A seat left without an output, as after a VT switch, takes the first one
// there is, and the one it had as soon as the outputs' names tell which that is.
func TestEnsureOutput(t *testing.T) {
	wm := &WM{}
	s := &Seat{wm: wm, returnTo: "DP-2"}
	s.ensureOutput() // no outputs: nothing to pick
	if s.output != nil {
		t.Fatal("output picked with none there")
	}

	a, b := &Output{wm: wm, added: time.Now()}, &Output{wm: wm, added: time.Now()}
	wm.outputs = []*Output{a, b}
	s.ensureOutput()
	if s.output != a {
		t.Error("seat didn't take the first output while they have no names")
	}
	a.name, b.name = "DP-1", "DP-2"
	s.ensureOutput()
	if s.output != b {
		t.Error("seat didn't go back to its output")
	}

	// It goes back once: focus stays where the user moves it.
	s.output = a
	s.ensureOutput()
	if s.output != a {
		t.Error("seat's output changed while it had one")
	}

	// The output it had is gone: it stays on the first one.
	s.output, s.returnTo = nil, "DP-3"
	s.ensureOutput()
	if s.output != a || s.returnTo != "" {
		t.Errorf("seat still waits for output %q, which is gone", s.returnTo)
	}
}

// Windows that show without anyone choosing one, as after a monitor was
// unplugged, still leave one focused.
func TestEnsureFocus(t *testing.T) {
	o := &Output{tagset: [2]uint32{1, 1}}
	other := &Output{tagset: [2]uint32{1, 1}}
	a, b := &Window{tags: 1}, &Window{tags: 1}
	hidden, elsewhere := &Window{tags: 2}, &Window{tags: 1}
	for _, w := range []*Window{hidden, a, b} {
		o.attachBottom(w, w.tags)
	}
	other.attachBottom(elsewhere, 1)

	tests := []struct {
		name          string
		focused, want *Window
	}{
		{"nothing focused", nil, a},
		{"focused window hidden", hidden, a},
		{"focused window on another output", elsewhere, a},
		{"focused window shows", b, b},
	}
	for _, tt := range tests {
		s := &Seat{output: o, focused: tt.focused}
		s.ensureFocus()
		if s.focused != tt.want {
			t.Errorf("%s: wrong window focused", tt.name)
		}
		if o.lastFocused() != tt.want {
			t.Errorf("%s: the focused window isn't the output's last focused", tt.name)
		}
	}

	// A window waiting for its output to come back keeps its focus.
	parked := &Window{tags: 1}
	s := &Seat{output: o, focused: parked}
	s.ensureFocus()
	if s.focused != parked {
		t.Error("lost the focused window while its output is away")
	}
}

// Windows set aside when the last output went away (a VT switch) go back to
// it with their tags and order; with another output instead, they go to its
// shown tags.
func TestAdoptParked(t *testing.T) {
	park := func(wm *WM, tags ...uint32) []*Window {
		var ws []*Window
		for _, tg := range tags {
			w := &Window{wm: wm, tags: tg, parkedOn: "eDP-1"}
			if tg == 0 {
				w.scratch = "term"
			}
			ws = append(ws, w)
			wm.windows = append(wm.windows, w)
		}
		wm.parked = slices.Clone(ws)
		return ws
	}

	wm := &WM{}
	ws := park(wm, 1<<2, 1, 0) // tag 3, tag 1, a hidden scratchpad
	o := &Output{wm: wm, tagset: [2]uint32{1, 1}, added: time.Now()}
	wm.outputs = []*Output{o}
	wm.adoptParked() // not named yet: the windows wait
	if ws[0].output != nil {
		t.Fatal("parked window adopted by an unnamed output")
	}
	o.name = "eDP-1"
	wm.adoptParked()
	for i, want := range []uint32{1 << 2, 1, 0} {
		if ws[i].output != o || ws[i].tags != want {
			t.Errorf("window %d: output %v, tags %#b; want back on eDP-1 with %#b", i, ws[i].output, ws[i].tags, want)
		}
	}
	if !slices.Equal(o.clients, ws) {
		t.Error("stacking order not kept")
	}
	if len(wm.parked) != 0 {
		t.Error("windows still parked")
	}

	wm = &WM{}
	ws = park(wm, 1<<2)
	other := &Output{wm: wm, name: "HDMI-A-1", tagset: [2]uint32{1 << 4, 1 << 4}}
	wm.outputs = []*Output{other}
	wm.adoptParked()
	if ws[0].output != other || ws[0].tags != 1<<4 {
		t.Errorf("on another output: tags %#b, want its shown tags %#b", ws[0].tags, uint32(1<<4))
	}
}

// When the last visible window on a seat's output closes, forget must mark
// resend so syncFocus sends ClearFocus instead of leaving river's seat
// focused on the closed window.
func TestForgetLastWindowResendsClearFocus(t *testing.T) {
	wm := &WM{}
	o := &Output{wm: wm, tagset: [2]uint32{1, 1}}
	wm.outputs = []*Output{o}
	w := &Window{wm: wm}
	o.attach(w)
	s := &Seat{wm: wm, output: o, focused: w, sent: w}

	o.detach(w)
	s.forget(w)
	if s.focused != nil {
		t.Fatalf("focused = %v, want nil", s.focused)
	}
	if !s.resend {
		t.Fatal("resend = false after forgetting sent window with no fallback; syncFocus would skip ClearFocus")
	}
}

func TestUnlockResendsFocusPerSeat(t *testing.T) {
	w := &Window{}
	window := &Seat{focused: w, sent: w}
	empty := &Seat{}
	exclusive := &Seat{focused: w, sent: w, layerFocus: layerFocusExclusive}
	onDemand := &Seat{focused: w, sent: w, layerFocus: layerFocusNonExclusive}
	wm := &WM{
		log:    slog.New(slog.DiscardHandler),
		locked: true,
		seats:  []*Seat{window, empty, exclusive, onDemand},
	}

	wm.HandleRiverWindowManagerV1SessionUnlocked(t.Context())
	if wm.locked {
		t.Error("session still locked")
	}
	if window.focused != w || !window.resend {
		t.Error("unlock should resend focus for the selected window")
	}
	if !empty.resend {
		t.Error("unlock should resend clear focus on an empty seat")
	}
	for _, s := range []*Seat{exclusive, onDemand} {
		if s.focused != w || s.sent != w || s.resend {
			t.Errorf("unlock disturbed layer focus %d", s.layerFocus)
		}
	}
}

// Restored windows stack as they were, below the ones that opened while swm
// restarted, in whatever order river lists them.
func TestRestack(t *testing.T) {
	tests := []struct {
		name          string
		stack, listed []string
		want          []string
	}{
		{"saved order", []string{"a", "b", "c"}, []string{"c", "a", "b"}, []string{"a", "b", "c"}},
		{"new window listed first", []string{"a", "b"}, []string{"new", "b", "a"}, []string{"a", "b", "new"}},
		{"new window listed last", []string{"a", "b"}, []string{"b", "a", "new"}, []string{"a", "b", "new"}},
		{"no order saved", nil, []string{"b", "a"}, []string{"b", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wm := &WM{}
			wm.persist.saved = &state.State{Stack: tt.stack}
			for _, id := range tt.listed {
				if w := (&Window{wm: wm, id: id}); id == "new" {
					wm.raise(w)
				} else {
					wm.restack(w)
				}
			}
			var got []string
			for _, w := range wm.raised {
				got = append(got, w.id)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("stacked %v, want %v", got, tt.want)
			}
		})
	}
}

// A new swm knows from the saved state which windows dialogs belong to. What river
// says since counts instead, and one that closed gives its dialogs to its parent.
func TestRestoreParents(t *testing.T) {
	for _, tt := range []struct {
		name  string
		saved map[string]string
		open  []string
		told  map[string]string // what river said since: a parent, or "" for none
		want  map[string]string
	}{
		{"kept", map[string]string{"c": "b", "b": "a"}, []string{"c", "b", "a"}, nil, map[string]string{"c": "b", "b": "a"}},
		{"nothing saved", nil, []string{"a", "b"}, map[string]string{"b": "a"}, map[string]string{"b": "a"}},
		{"moved", map[string]string{"c": "b"}, []string{"a", "b", "c"}, map[string]string{"c": "a"}, map[string]string{"c": "a"}},
		{"parted", map[string]string{"c": "b", "b": "a"}, []string{"a", "b", "c"}, map[string]string{"c": ""}, map[string]string{"b": "a"}},
		{"closed", map[string]string{"b": "a"}, []string{"b"}, map[string]string{"b": ""}, nil},
		{"two closed", map[string]string{"d": "c", "c": "b", "b": "a"}, []string{"d", "a"}, map[string]string{"d": ""}, map[string]string{"d": "a"}},
		{"turned round", map[string]string{"b": "a"}, []string{"a", "b"}, map[string]string{"a": "b"}, map[string]string{"a": "b"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wm := &WM{persist: persist{saved: &state.State{Parents: tt.saved}}}
			for _, id := range tt.open {
				wm.windows = append(wm.windows, &Window{wm: wm, id: id})
			}
			for id, parent := range tt.told {
				w := wm.windowWithID(id)
				w.HandleRiverWindowV1Parent(t.Context(), proto.RiverWindowV1{})
				if parent != "" {
					delete(wm.persist.saved.Parents, id) // as when it's told that one
					w.parent, w.noParent = wm.windowWithID(parent), false
				}
			}
			wm.restoreParents()
			for _, w := range wm.windows {
				if w.parent != wm.windowWithID(tt.want[w.id]) {
					t.Errorf("%s doesn't belong to %q", w.id, tt.want[w.id])
				}
			}
		})
	}
}

// A circle of parents never makes swm hang, whether it comes from the state file,
// from river or from both.
func TestParentCircle(t *testing.T) {
	type link struct{ dialog, parent string }
	for _, tt := range []struct {
		name   string
		saved  string // the parents in the state file
		before []link // what river says before they're restored
		after  []link // and after that
	}{
		{name: "saved, of one", saved: `{"a":"a"}`},
		{name: "saved, of two", saved: `{"a":"b","b":"a"}`},
		{name: "saved, of closed ones", saved: `{"a":"x","x":"y","y":"x"}`},
		{name: "told", saved: `{}`, after: []link{{"a", "b"}, {"b", "a"}}},
		{name: "told, with a saved dialog", saved: `{"c":"a"}`, before: []link{{"a", "b"}, {"b", "a"}}},
		{name: "saved, then told", saved: `{"b":"a"}`, after: []link{{"a", "b"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", dir)
			t.Setenv("WAYLAND_DISPLAY", "wayland-1")
			file := filepath.Join(dir, "stream-wayland-1.state.json")
			if err := os.WriteFile(file, []byte(`{"version":1,"parents":`+tt.saved+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			wm := &WM{log: slog.New(slog.DiscardHandler)}
			wm.loadState()
			if n := strings.Count(tt.saved, ":"); len(wm.persist.saved.Parents) != n {
				t.Fatalf("loaded %v, want %d parents", wm.persist.saved.Parents, n)
			}
			for _, id := range []string{"a", "b", "c", "dialog", "fullscreen"} {
				wm.windows = append(wm.windows, &Window{wm: wm, id: id})
			}
			tell := func(links []link) {
				for _, l := range links {
					delete(wm.persist.saved.Parents, l.dialog)
					wm.windowWithID(l.dialog).parent = wm.windowWithID(l.parent)
				}
			}

			done := make(chan struct{})
			go func() {
				defer close(done)
				tell(tt.before)
				wm.restoreParents()
				tell(append(tt.after, link{"dialog", "a"}))
				if d := wm.windowWithID("dialog"); !d.belongsTo(wm.windowWithID("a")) {
					t.Error("the dialog doesn't belong to its parent")
				} else if d.belongsTo(wm.windowWithID("fullscreen")) {
					t.Error("the dialog belongs to another window")
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("swm hangs")
			}
		})
	}
}

func TestParkedScratchpad(t *testing.T) {
	cfg := config.Default()
	wm := &WM{log: slog.New(slog.DiscardHandler), cfg: cfg}
	o := &Output{wm: wm, tagset: [2]uint32{1, 1}}
	w := &Window{wm: wm, scratch: "term", parkedOn: "DP-1"}
	wm.windows = []*Window{w}
	s := &Seat{wm: wm, output: o}
	wm.exec(s, command.Command{Name: "scratchpad", Args: []string{"term"}}, nil)
	if w.output != nil {
		t.Error("moved")
	}
}

// A scratchpad that a reload dropped from the config while its monitor was away
// is an ordinary window when it comes back, and shows.
func TestDroppedScratchpadComesBack(t *testing.T) {
	for _, name := range []string{"DP-1", "DP-2"} { // its own monitor, another one
		wm := &WM{log: slog.New(slog.DiscardHandler)}
		o := &Output{wm: wm, name: name, tagset: [2]uint32{0b10, 1}}
		wm.outputs = []*Output{o}
		wm.seats = []*Seat{{wm: wm, output: o}}
		dropped := &Window{wm: wm, parkedOn: "DP-1"}
		putAway := &Window{wm: wm, parkedOn: "DP-1", scratch: "term"}
		wm.parked = []*Window{dropped, putAway}
		wm.adoptParked()
		if dropped.tags != 0b10 || putAway.tags != 0 {
			t.Errorf("on %s: dropped one on tags %#b, put away one on %#b", name, dropped.tags, putAway.tags)
		}
	}
}

// A reload also changes the values of a monitor that is unplugged, for when it
// returns, except those the user changed.
func TestFollowDefaultsUnplugged(t *testing.T) {
	old, now := config.Default(), config.Default()
	now.Gap, now.Layout, now.NMaster, now.MFact = old.Gap+5, layout.Monocle, old.NMaster+1, old.MFact+0.1
	tile, monocle, floating := layout.Tile.String(), layout.Monocle.String(), layout.Floating.String()
	so := &state.Output{Gap: old.Gap, Tags: []state.Tag{
		{Layouts: [2]string{tile, tile}, NMaster: old.NMaster, MFact: old.MFact},
		{Layouts: [2]string{tile, floating}, NMaster: old.NMaster + 3, MFact: 0.3},
	}}
	wm := &WM{cfg: now, persist: persist{outputs: map[string]*state.Output{"DP-1": so}}}
	wm.followDefaults(old)
	want := &state.Output{Gap: now.Gap, Tags: []state.Tag{
		{Layouts: [2]string{monocle, monocle}, NMaster: now.NMaster, MFact: now.MFact},
		{Layouts: [2]string{monocle, floating}, NMaster: old.NMaster + 3, MFact: 0.3},
	}}
	if !reflect.DeepEqual(so, want) {
		t.Errorf("got %+v, want %+v", so, want)
	}
}

// An older state file doesn't say where the monitors were: floating windows then
// keep the place they have.
func TestAreaOf(t *testing.T) {
	now, saved := layout.Rect{W: 1280, H: 720}, layout.Rect{X: 1280, W: 1920, H: 1080}
	p := persist{outputs: map[string]*state.Output{"old": {}, "new": {Area: state.Rect(saved)}}}
	for name, want := range map[string]layout.Rect{"old": now, "new": saved, "unknown": now} {
		if got := p.areaOf(name, now); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

// An X11 program can open a floating window and a dialog of it at once. The
// dialog is placed first, and belongs in the middle too.
func TestPlaceDialogBeforeParent(t *testing.T) {
	wm := &WM{log: slog.New(slog.DiscardHandler)}
	o := &Output{wm: wm, tagset: [2]uint32{1, 1}, usable: layout.Rect{W: 1280, H: 720}}
	parent := &Window{wm: wm, output: o, tags: 1, floating: true, width: 600, height: 400}
	dialog := &Window{wm: wm, output: o, tags: 1, floating: true, width: 300, height: 200, parent: parent}
	o.place(dialog)
	o.place(parent)
	if want := (layout.Rect{X: 490, Y: 260, W: 300, H: 200}); dialog.float != want {
		t.Errorf("dialog at %v, want %v", dialog.float, want)
	}
}
