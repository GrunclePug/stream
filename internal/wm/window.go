package wm

import (
	"context"
	"time"

	"github.com/grunclepug/stream/internal/layout"
	"github.com/grunclepug/stream/internal/proto"
	"github.com/grunclepug/stream/internal/state"
	"hazelnut.eclair.cafe/wlcl"
)

const allEdges = proto.RiverWindowV1EdgesTop | proto.RiverWindowV1EdgesBottom |
	proto.RiverWindowV1EdgesLeft | proto.RiverWindowV1EdgesRight

// Window is a river window: an xdg_toplevel or an Xwayland window.
type Window struct {
	proto.RiverWindowV1Stub

	wm   *WM
	obj  proto.RiverWindowV1
	node proto.RiverNodeV1

	id     string // river's identifier: unique and never reused
	appID  string
	title  string
	parent *Window
	// noParent is set once river says it has none; until then, a dialog from before
	// swm started has the one in the saved state.
	noParent bool

	// Size hints; 0 means no preference.
	minW, minH, maxW, maxH int32

	// width and height are the content dimensions river last reported.
	width, height int32
	// resized is set when they change, and cleared once that is dealt with:
	// a tiled arrange checks that the window took the size it was given, and a
	// floating window's size is taken over. While it's false, a window that was
	// asked to change its size hasn't done so yet.
	resized bool
	// refusedW and refusedH are the size a tiled window last took on its
	// own and was asked out of. Taking it again keeps it, so a program
	// that insists isn't asked forever.
	refusedW, refusedH int32

	output *Output
	// While its output is away, with no other to move to, a window waits for
	// the output called parkedOn, which was at parkedAt. One that does move keeps
	// parkedOn until finishRestore has put it in its place.
	parkedOn string
	parkedAt layout.Rect
	// home is where the window was before its output went away, and goes back to
	// with it. nil if it's there, or the user put it elsewhere since.
	home     *state.Home
	tags     uint32 // a bitmask: bit 0 is tag 1; 0 for a hidden scratchpad
	scratch  string // the scratchpad this window is, if any
	floating bool
	// float is the content geometry a floating window, or any window in the
	// floating layout, should have; box is the one it has. A zero width means
	// not placed yet.
	float layout.Rect
	// slot is the outer box the layout gave a tiled window this round.
	slot   layout.Rect
	tiled  bool
	hidden bool // hidden on river's side, because its tags aren't shown
	// weight is the window's share of its column's height relative to its
	// neighbours (dwm's cfacts); 0 means the default, 1.
	weight float64

	// resizing is set during a resize, which drags the edges in dragged. The
	// opposite edges stay in place, whatever sizes the window takes, up to
	// resizeWait after resizeEnd or until it's moved, tiled or fullscreen.
	resizing  bool
	resizeEnd time.Time
	dragged   uint32

	fullscreen        bool
	fullscreenOn      *Output // where river was last asked to show it fullscreen
	fullscreenRequest bool
	fullscreenWish    *Output // the output the request named, if any
	exitRequest       bool

	// What swm last told river, so unchanged state isn't resent.
	proposedW, proposedH int32
	proposed             bool
	tiledEdges           uint32
	decorationHint       uint32
	decorationPending    bool

	// waiting is set for a window that opened behind a fullscreen one, or had
	// the focus until one covered it. It's focused next once it can be seen.
	waiting bool
	// started is set for a window that opened since one last gave up the focus to
	// a fullscreen window. If it goes fullscreen too, as a game does, it's what the
	// user is at now, and the one that gave up the focus doesn't get it back.
	started bool

	new      bool      // not seen by a manage sequence yet
	restored bool      // the previous swm managed it
	shown    time.Time // when it first had a size, unless it's restored
	closed   bool
}

func newWindow(wm *WM, obj proto.RiverWindowV1) *Window {
	w := &Window{wm: wm, obj: obj, node: obj.GetNode(), new: true}
	obj.SetUserData(w)
	return w
}

// accept starts managing a window river reported.
func (w *Window) accept() {
	w.new = false
	w.obj.SetCapabilities(proto.RiverWindowV1CapabilitiesFullscreen)
}

func (w *Window) destroy() {
	w.node.Destroy()
	w.obj.Destroy()
}

// openWait is how long a window counts as just opening after it first shows.
const openWait = 2 * time.Second

func (w *Window) opening() bool {
	return !w.restored && (w.width == 0 || time.Since(w.shown) < openWait)
}

// belongsTo reports whether w is a dialog of p, or of one of its dialogs.
func (w *Window) belongsTo(p *Window) bool {
	a := w.parent
	for range w.wm.windows { // no chain is longer, so a circle ends here too
		if a == nil || a == p {
			break
		}
		a = a.parent
	}
	return a != nil && a == p
}

// fixedSize reports whether the window can't be resized, which makes dwm
// float it.
func (w *Window) fixedSize() bool {
	return w.maxW > 0 && w.maxH > 0 && w.minW == w.maxW && w.minH == w.maxH
}

// manageRequests applies what the window asked for since the last manage
// sequence.
func (w *Window) manageRequests() {
	if w.decorationPending {
		w.decorationPending = false
		if w.decorationHint != proto.RiverWindowV1DecorationHintOnlySupportsCsd {
			w.obj.UseSsd()
		}
	}
	if w.output == nil {
		return
	}
	if w.fullscreenRequest {
		// A scratchpad that is put away stays away.
		if o := w.fullscreenWish; o != nil && o != w.output && !o.removed && w.tags != 0 {
			w.wm.sendToOutput(w, o, true)
			for _, s := range w.wm.seats {
				if s.focused == w {
					s.focus(w) // the focus goes along
				}
			}
		}
		w.setFullscreen(true)
	}
	if w.exitRequest {
		w.setFullscreen(false)
	}
	w.fullscreenRequest, w.fullscreenWish, w.exitRequest = false, nil, false
}

// setFullscreen makes the window cover its output, or puts it back in the
// layout. A window that opened behind it then takes the focus.
func (w *Window) setFullscreen(on bool) {
	if on == w.fullscreen {
		return
	}
	w.fullscreen = on
	if on {
		w.dragged = 0
		w.obj.Fullscreen(w.output.obj)
		w.fullscreenOn = w.output
		w.obj.InformFullscreen()
		return
	}
	w.obj.ExitFullscreen()
	w.obj.InformNotFullscreen()
	w.proposed = false // the next arrange must propose and position again
	w.output.raiseLast()
	for _, s := range w.wm.seats {
		if s.focused == w {
			s.refocus()
		}
	}
}

func (w *Window) weightOr1() float64 {
	if w.weight <= 0 {
		return 1
	}
	return w.weight
}

// visible reports whether the window is on one of its output's shown tags.
func (w *Window) visible() bool {
	return w.output != nil && w.tags&w.output.tags() != 0
}

func (w *Window) setHidden(hidden bool) {
	if hidden == w.hidden {
		return
	}
	w.hidden = hidden
	if hidden {
		w.obj.Hide()
	} else {
		w.obj.Show()
	}
}

// propose asks the window to take content dimensions width x height, unless
// that's what it was last asked. Zero lets the window choose.
func (w *Window) propose(width, height int32) {
	if w.proposed && w.proposedW == width && w.proposedH == height {
		return
	}
	w.obj.ProposeDimensions(width, height)
	w.proposedW, w.proposedH, w.proposed = width, height, true
	w.refusedW, w.refusedH = 0, 0
	w.resized = false
}

// keepSize lets the window have the size it took, without asking for it.
func (w *Window) keepSize() {
	w.proposedW, w.proposedH = w.width, w.height
	w.resized = false
}

// box is the window's content geometry as it is on screen: a floating window
// may not have the size it should, because it only takes some sizes or is slow
// to change.
func (w *Window) box() layout.Rect {
	if w.tiled {
		return w.slot.Inset(w.wm.cfg.BorderWidth)
	}
	if w.width <= 0 || w.height <= 0 {
		return w.float
	}
	b := layout.Rect{X: w.float.X, Y: w.float.Y, W: w.width, H: w.height}
	if w.dragged&proto.RiverWindowV1EdgesLeft != 0 {
		b.X += w.float.W - b.W
	}
	if w.dragged&proto.RiverWindowV1EdgesTop != 0 {
		b.Y += w.float.H - b.H
	}
	return b
}

// resizeWait is how long a slow window has to follow a resize. A change of size
// after that is its own.
const resizeWait = 2 * time.Second

// settle ends what a resize kept in place: from here on, the window's top left
// corner stays put.
func (w *Window) settle() {
	if w.dragged != 0 {
		b := w.box()
		w.float.X, w.float.Y = b.X, b.Y
		w.dragged = 0
	}
}

// untile gives a tiled window the floating geometry it has on screen.
func (w *Window) untile() {
	w.float, w.tiled = w.box(), false
}

// shiftFloat keeps a window's place relative to its output when that moves, or
// the window changes outputs, between the areas from and to. A tiled window has
// a place too, in case it floats where it goes.
func (w *Window) shiftFloat(from, to layout.Rect) {
	if w.tiled {
		w.untile()
	}
	if w.float.W > 0 {
		w.float.X += to.X - from.X
		w.float.Y += to.Y - from.Y
	}
}

// keepInside moves a floating window so that all of it, or at least its top
// left corner, is inside area, borders included.
func (w *Window) keepInside(area layout.Rect) {
	area = area.Inset(w.wm.cfg.BorderWidth)
	if w.float.W > 0 {
		w.float.X = max(min(w.float.X, area.X+area.W-w.float.W), area.X)
		w.float.Y = max(min(w.float.Y, area.Y+area.H-w.float.H), area.Y)
	}
}

// keepReachable brings back a floating window that is entirely outside area,
// as dwm does. One that is partly outside was put there.
func (w *Window) keepReachable(area layout.Rect) {
	f := w.float
	if f.X >= area.X+area.W || f.X+f.W <= area.X || f.Y >= area.Y+area.H || f.Y+f.H <= area.Y {
		w.keepInside(area)
	}
}

// setTiledEdges tells the window which of its edges touch the tiled layout.
func (w *Window) setTiledEdges(edges uint32) {
	if w.tiledEdges != edges {
		w.obj.SetTiled(edges)
		w.tiledEdges = edges
	}
}

func (w *Window) HandleRiverWindowV1Closed(ctx context.Context) {
	w.closed = true
}

// HandleRiverWindowV1Identifier takes up what the window asked the previous swm for,
// if that is still to be done. river tells it only once, and names the window before
// it passes on anything newer.
func (w *Window) HandleRiverWindowV1Identifier(ctx context.Context, identifier string) {
	w.id = identifier
	w.restored = w.wm.persist.saved.Windows[identifier] != nil
	if on, ok := w.wm.persist.saved.Requests[identifier]; ok {
		w.fullscreenRequest, w.exitRequest = on, !on
	}
}

func (w *Window) HandleRiverWindowV1AppId(ctx context.Context, appID wlcl.NullString) {
	w.appID = appID.String
}

func (w *Window) HandleRiverWindowV1Title(ctx context.Context, title wlcl.NullString) {
	w.title = title.String
}

// HandleRiverWindowV1Parent notes the window that w is a dialog of. river tells it
// only when it changes, also to a new swm: see restoreParents.
func (w *Window) HandleRiverWindowV1Parent(ctx context.Context, parent proto.RiverWindowV1) {
	w.parent, w.noParent = nil, !parent.IsSet()
	if parent.IsSet() {
		delete(w.wm.persist.saved.Parents, w.id)
		w.parent = parent.UserData().(*Window)
	}
}

func (w *Window) HandleRiverWindowV1DimensionsHint(ctx context.Context, minW, minH, maxW, maxH int32) {
	w.minW, w.minH, w.maxW, w.maxH = minW, minH, maxW, maxH
}

func (w *Window) HandleRiverWindowV1Dimensions(ctx context.Context, width, height int32) {
	if w.width == 0 {
		w.shown = time.Now()
	}
	if width != w.width || height != w.height {
		if !w.resizing && time.Since(w.resizeEnd) > resizeWait {
			w.settle()
		}
		w.resized = true
	}
	w.width, w.height = width, height
}

// offSize reports whether a tiled window changed to a size other than the
// one it was last asked to take, as an X11 program that resizes itself
// does (river lets it), and hasn't already been asked out of that size.
func (w *Window) offSize() bool {
	return w.resized && w.proposed &&
		(w.width != w.proposedW || w.height != w.proposedH) &&
		(w.width != w.refusedW || w.height != w.refusedH)
}

// HandleRiverWindowV1DecorationHint asks every window that can do it for
// server-side decorations: swm draws borders and nothing else, so windows
// lose their title bars.
func (w *Window) HandleRiverWindowV1DecorationHint(ctx context.Context, hint uint32) {
	w.decorationHint, w.decorationPending = hint, true
}

// HandleRiverWindowV1FullscreenRequested notes the output the program names,
// except for a window that is just opening, which stays where the user is: SDL
// names the first output then, some of it only once the window shows, so games
// would leave the output they were started for.
func (w *Window) HandleRiverWindowV1FullscreenRequested(ctx context.Context, output proto.RiverOutputV1) {
	w.fullscreenRequest, w.fullscreenWish, w.exitRequest = true, nil, false
	if output.IsSet() && !w.opening() {
		w.fullscreenWish = output.UserData().(*Output)
	}
}

func (w *Window) HandleRiverWindowV1ExitFullscreenRequested(ctx context.Context) {
	w.exitRequest, w.fullscreenRequest = true, false
}
