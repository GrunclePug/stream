package wm

import (
	"context"
	"slices"
	"time"

	"github.com/grunclepug/stream/internal/config"
	"github.com/grunclepug/stream/internal/proto"
)

// layerFocus is which kind of keyboard focus a layer surface (a launcher, a
// bar) has on a seat.
type layerFocus int

const (
	layerFocusNone layerFocus = iota
	layerFocusExclusive
	layerFocusNonExclusive
)

// Seat is a group of input devices with one keyboard focus.
type Seat struct {
	proto.RiverSeatV1Stub
	proto.RiverLayerShellSeatV1Stub

	wm    *WM
	obj   proto.RiverSeatV1
	layer proto.RiverLayerShellSeatV1

	focused *Window
	output  *Output // the focused monitor, dwm's selmon
	// yielded is the window that had the focus until a fullscreen one covered it,
	// as when they share a monitor while the other is unplugged. It gets the focus
	// back when they part, unless another window was focused since, or one that
	// opened since has it (Window.started).
	yielded *Window
	// returnTo names the output to focus once the outputs are known: the
	// focused one before the previous swm stopped, or before every output
	// went away.
	returnTo string

	// sent is the window river was last asked to focus. When river's focus
	// may differ (a layer surface or lock screen took it), resend is set.
	sent   *Window
	resend bool

	layerFocus layerFocus

	// bindings are this seat's river binding objects for every mode, made
	// from config generation bindingsGen.
	bindings    []*binding
	bindingsGen int
	pressed     []pressed

	op       pointerOp
	requests []dragRequest

	// Pointer state reported since the last manage sequence.
	hovered    *Window
	interacted *Window
	px, py     int32
	moved      bool
	// lastHovered is the window the pointer was last over, or nil if it moved
	// off it since, and locked whether the session was locked, both as of the
	// last manage sequence.
	lastHovered *Window
	locked      bool

	removed bool
}

func newSeat(wm *WM, obj proto.RiverSeatV1) *Seat {
	s := &Seat{wm: wm, obj: obj, resend: true}
	obj.SetUserData(s)
	s.layer = wm.layerShell.GetSeat(obj)
	s.layer.SetUserData(s)
	if len(wm.outputs) > 0 {
		s.output = wm.outputs[0]
	}
	if len(wm.seats) == 0 {
		s.returnTo, wm.persist.saved.FocusedOutput = wm.persist.saved.FocusedOutput, ""
	}
	return s
}

func (s *Seat) destroyIfRemoved() bool {
	if !s.removed {
		return false
	}
	for _, b := range s.bindings {
		b.destroy()
	}
	s.layer.Destroy()
	s.obj.Destroy()
	return true
}

// forget drops every reference to a window that closed, and moves focus on
// to the window focused before it, as dwm does.
func (s *Seat) forget(w *Window) {
	if s.hovered == w {
		s.hovered = nil
	}
	if s.lastHovered == w {
		s.lastHovered = nil
	}
	if s.interacted == w {
		s.interacted = nil
	}
	for i := range s.pressed {
		if s.pressed[i].target == w {
			s.pressed[i].target = nil
		}
	}
	s.requests = slices.DeleteFunc(s.requests, func(r dragRequest) bool { return r.w == w })
	if s.op.w == w || s.op.below == w {
		s.endOp()
	}
	if s.yielded == w {
		s.yielded = nil
	}
	if s.sent == w {
		s.sent, s.resend = nil, true
	}
	if s.focused == w {
		s.focused = nil
		s.refocus()
	}
}

// focus gives w the keyboard focus and makes its output the focused one. A
// nil w leaves the seat with no window focused.
func (s *Seat) focus(w *Window) {
	s.focused, s.yielded = w, nil
	if w == nil || w.output == nil {
		return
	}
	s.output, w.waiting = w.output, false
	w.output.touch(w)
}

// focusRaise focuses w and, if it floats, raises it: what dwm does on a
// click or a keyboard focus change, unlike on hover.
func (s *Seat) focusRaise(w *Window) {
	s.focus(w)
	if w != nil && w.output != nil && w.output.isFloating(w) {
		s.wm.raise(w)
	}
}

// pass is focusRaise when it isn't the user who chooses w. The window that gave up
// the focus still gets it back if it's only another fullscreen one that has it now.
func (s *Seat) pass(w *Window) {
	y := s.yielded
	s.focusRaise(w)
	if w != nil && w.fullscreen && y != nil && y != w && y.visible() {
		s.yielded = y
	}
}

// ensureOutput gives a seat without an output, as after a VT switch, the
// first one, and moves it to the one it had once the outputs' names are known.
func (s *Seat) ensureOutput() {
	if len(s.wm.outputs) == 0 {
		return
	}
	if s.output == nil {
		s.output = s.wm.outputs[0]
	}
	if s.returnTo == "" || s.wm.awaitingNames() {
		return
	}
	if o := s.wm.outputNamed(s.returnTo); o != nil {
		s.output = o
	}
	s.returnTo = ""
}

// ensureFocus keeps a window focused whenever the focused output shows any, as
// dwm's focus(NULL) does: windows can come and go without a command or the
// pointer choosing one, as when a monitor is unplugged. While a fullscreen
// window shows, that is the one, so what is typed never goes to a window that
// can't be seen.
func (s *Seat) ensureFocus() {
	if y := s.yielded; y != nil && y.fullscreen {
		s.yielded = nil // it covers its monitor itself now
	} else if y != nil && y.visible() && y.output.covering() == nil {
		if s.atStarted() {
			s.yielded = nil
		} else {
			s.focusRaise(y.output.lastFocused()) // y, or one that opened since
		}
	}
	w := s.focused
	if s.output == nil || (w != nil && w.output == nil) {
		return // the focused window waits for its output to come back
	}
	last, f := s.output.lastFocused(), s.output.covering()
	if w == nil || w.output != s.output || !w.visible() || (f != nil && w.fullscreen) {
		w = last // which is f, if there is one
	}
	if f != nil && f != w {
		w.waiting = true
		w.output.touch(w) // still after those that opened behind f with it
		s.focusRaise(f)
		s.yielded = w
		for _, o := range s.wm.windows {
			o.started = false // only one that opens from now on keeps the focus from w
		}
	} else if w != s.focused || w != last {
		s.pass(w)
	} else if w != nil {
		w.output.touch(w) // one that opened on a hidden tag isn't next
	}
}

// atStarted reports whether the focused output is covered by a window that opened
// since one gave up the focus (Window.started). It counts what programs asked for
// while the outputs or swm were away, which is done only after this.
func (s *Seat) atStarted() bool {
	if s.output == nil {
		return false
	}
	for _, w := range s.output.focusOrder {
		if o := w.fullscreenWish; o != nil && o != s.output && !o.removed {
			continue // it goes there: see manageRequests
		}
		if w.visible() && (w.fullscreen || w.fullscreenRequest) && !w.exitRequest {
			return w.started
		}
	}
	return false
}

// focusOutput moves focus to o and the window last focused there.
func (s *Seat) focusOutput(o *Output) {
	s.output = o
	s.focus(o.lastFocused())
}

// relayWait is how long pointer motion means nothing after an output went away
// or moved. river moves the pointer along then, in steps before or after the
// change itself, and reports them with the next manage sequence. One is asked
// for when the wait is over, and is the last one to ignore it.
const relayWait = 300 * time.Millisecond

// noteRelaid starts that wait.
func (wm *WM) noteRelaid() {
	wm.relaid = time.Now()
	time.AfterFunc(relayWait, wm.poke)
}

// manageInput turns pointer events into focus changes. As in dwm, focus
// follows the pointer only when it moves onto another window, and not when one
// ends up under it. Motion is compared with the window under the pointer, not
// with pointer_enter, which river may report in a later manage sequence. Over no
// window, any motion focuses the monitor: bars rely on that.
func (s *Seat) manageInput() {
	// Moving the pointer behind the lock screen, as to wake the monitors,
	// means nothing to the windows, nor does what it's over after unlocking.
	locked := s.locked || s.wm.locked
	s.locked = s.wm.locked
	// Nor does river moving it when an output went away.
	relaid := !s.wm.relaid.IsZero()

	if w := s.interacted; w != nil && w.output != nil && !locked {
		s.focusRaise(w)
		// A layer surface or an X11 menu may have the keyboard: the click
		// takes it back, also for the window that was focused already.
		s.resend = true
	}
	if s.moved && !locked && !relaid {
		switch h := s.hovered; {
		case h != nil && h.output != nil && h != s.lastHovered:
			s.focus(h)
		case h == nil:
			if o := s.wm.outputAt(s.px, s.py); o != nil && o != s.output {
				s.focusOutput(o)
			}
		}
	}
	if s.moved || s.hovered != nil {
		s.lastHovered = s.hovered
	}
	s.interacted, s.moved = nil, false
}

// runBindings runs the commands of the bindings pressed since the last
// manage sequence, then any repeats that are due.
func (s *Seat) runBindings() {
	for _, p := range s.pressed {
		p.b.run(p.target, false)
	}
	s.pressed = s.pressed[:0]
	now := time.Now()
	for _, b := range s.bindings {
		b.repeat(now)
	}
}

// syncBindings makes river's bindings match the config, and enables those
// of the active mode. While the session is locked only -locked bindings
// work.
func (s *Seat) syncBindings() {
	wm := s.wm
	if s.bindings == nil || s.bindingsGen != wm.cfgGen {
		for _, b := range s.bindings {
			b.destroy()
		}
		s.bindings = s.bindings[:0]
		for _, m := range wm.cfg.Modes {
			for _, cfgs := range sameKey(m.Bindings, wm.cfg.Mod) {
				s.bindings = append(s.bindings, newBinding(s, m.Name, cfgs))
			}
		}
		s.bindingsGen = wm.cfgGen
	}
	for _, b := range s.bindings {
		b.setEnabled(b.mode == wm.mode && (!wm.locked || b.locked()))
	}
}

// sameKey groups a mode's bindings by key, in config order: bindings on
// the same key, once Mod is resolved, share a group.
func sameKey(bs []config.Binding, mod config.Modifiers) [][]config.Binding {
	var groups [][]config.Binding
	for _, b := range bs {
		i := slices.IndexFunc(groups, func(g []config.Binding) bool { return config.SameKey(g[0], b, mod) })
		if i < 0 {
			groups = append(groups, []config.Binding{b})
		} else {
			groups[i] = append(groups[i], b)
		}
	}
	return groups
}

// syncFocus tells river about a focus change, and only then: requesting
// focus in the same manage sequence a layer surface asks for it would take
// it away from that surface.
func (s *Seat) syncFocus() {
	if s.layerFocus == layerFocusExclusive || (!s.resend && s.sent == s.focused) {
		return
	}
	if s.focused != nil {
		s.wm.log.Debug("focus", "app_id", s.focused.appID, "title", s.focused.title)
		s.obj.FocusWindow(s.focused.obj)
	} else {
		s.wm.log.Debug("focus cleared")
		s.obj.ClearFocus()
	}
	s.sent, s.resend = s.focused, false
}

func (wm *WM) raise(w *Window) {
	wm.raised = slices.DeleteFunc(wm.raised, func(r *Window) bool { return r == w })
	wm.raised = append(wm.raised, w)
}

// focusedBySeat reports whether w has keyboard focus on any seat, which
// gives it the focused border colour.
func (wm *WM) focusedBySeat(w *Window) bool {
	for _, s := range wm.seats {
		if s.focused == w && s.layerFocus == layerFocusNone {
			return true
		}
	}
	return false
}

// outputAt returns the output containing the point x, y, if any.
func (wm *WM) outputAt(x, y int32) *Output {
	for _, o := range wm.outputs {
		if o.area.Contains(x, y) {
			return o
		}
	}
	return nil
}

func (s *Seat) HandleRiverSeatV1Removed(ctx context.Context) {
	s.removed = true
}

func (s *Seat) HandleRiverSeatV1PointerEnter(ctx context.Context, window proto.RiverWindowV1) {
	s.hovered = window.UserData().(*Window)
	s.wm.log.Debug("pointer enter", "app_id", s.hovered.appID)
}

func (s *Seat) HandleRiverSeatV1PointerLeave(ctx context.Context) {
	s.wm.log.Debug("pointer leave")
	s.hovered = nil
}

func (s *Seat) HandleRiverSeatV1PointerPosition(ctx context.Context, x, y int32) {
	s.px, s.py, s.moved = x, y, true
}

func (s *Seat) HandleRiverSeatV1WindowInteraction(ctx context.Context, window proto.RiverWindowV1) {
	s.interacted = window.UserData().(*Window)
}

func (s *Seat) HandleRiverLayerShellSeatV1FocusExclusive(ctx context.Context) {
	s.wm.log.Debug("layer surface took exclusive focus")
	s.layerFocus = layerFocusExclusive
}

// HandleRiverLayerShellSeatV1FocusNonExclusive leaves river's focus with the
// layer surface: swm considers its own request already sent, so it only asks
// again when focus actually moves.
func (s *Seat) HandleRiverLayerShellSeatV1FocusNonExclusive(ctx context.Context) {
	s.wm.log.Debug("layer surface took focus")
	s.layerFocus = layerFocusNonExclusive
	s.sent, s.resend = s.focused, false
}

// HandleRiverLayerShellSeatV1FocusNone gives focus back to swm's focused
// window once the layer surface lets go.
func (s *Seat) HandleRiverLayerShellSeatV1FocusNone(ctx context.Context) {
	s.wm.log.Debug("layer surface let focus go")
	s.layerFocus = layerFocusNone
	s.resend = true
}
