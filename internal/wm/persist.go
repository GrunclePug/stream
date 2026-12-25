package wm

import (
	"os"
	"slices"
	"time"

	"github.com/grunclepug/stream/internal/layout"
	"github.com/grunclepug/stream/internal/state"
)

// nameWait bounds how long windows wait for an output to report its name. It
// normally takes one round trip, but an output that can't be turned on has
// none.
const nameWait = 2 * time.Second

// persist holds what swm saves across restarts.
type persist struct {
	path string // "" when there's nowhere to save

	// saved is the state the previous swm left: windows and outputs are
	// restored from it as they appear.
	saved *state.State

	// outputs remembers every output seen, by name, including unplugged
	// ones, so a monitor that comes back gets its tags and layouts back.
	outputs map[string]*state.Output

	// reorder lists the outputs restored windows joined in this manage
	// sequence; their layout and focus order is put back afterwards.
	reorder []*Output
	// moved is set when some of those come from another output or went back to
	// theirs, so the floating ones may cover the window focused last.
	moved bool
	// focus is the window to focus once the saved windows are restored, and
	// yielded the one that gave it up to a fullscreen window.
	focus, yielded string

	written  []byte // what the file holds, so unchanged state isn't rewritten
	writeErr string // the last error writing it, logged once
}

func (wm *WM) loadState() {
	p := &wm.persist
	p.saved, p.outputs = state.New(), map[string]*state.Output{}
	path, err := state.Path()
	if err != nil {
		wm.log.Warn("state won't survive a restart: " + err.Error())
		return
	}
	p.path = path
	saved, err := state.Load(path)
	if err != nil {
		wm.log.Warn("ignoring saved state", "err", err)
	}
	p.saved, p.outputs = saved, saved.Outputs
	p.focus, p.yielded = saved.Focused, saved.Yielded
}

// restoreOutput gives a newly named output the tags and layouts it had.
func (o *Output) restoreOutput() {
	so := o.wm.persist.outputs[o.name]
	if so == nil {
		return
	}
	if so.Tagset[0]&allTags != 0 && so.Tagset[1]&allTags != 0 && so.Seltags&^1 == 0 {
		o.tagset = [2]uint32{so.Tagset[0] & allTags, so.Tagset[1] & allTags}
		o.seltags = so.Seltags
	}
	o.gap = max(so.Gap, 0)
	for i, t := range so.Tags {
		if i >= len(o.pertag) {
			break
		}
		pt := &o.pertag[i]
		for j, name := range t.Layouts {
			if k, ok := layout.KindNamed(name); ok {
				pt.kinds[j] = k
			}
		}
		pt.sel = t.Sel & 1
		pt.nmaster = max(t.NMaster, 0)
		if t.MFact >= 0.05 && t.MFact <= 0.95 {
			pt.mfact = t.MFact
		}
	}
}

// restoreOrder puts the windows from before in the order they opened in, which river
// doesn't keep, and those that opened since after them.
func (wm *WM) restoreOrder() {
	opened := wm.persist.saved.Opened
	place := func(w *Window) int {
		if i := slices.Index(opened, w.id); i >= 0 {
			return i
		}
		return len(opened)
	}
	slices.SortStableFunc(wm.windows, func(a, b *Window) int { return place(a) - place(b) })
	wm.persist.saved.Opened = nil
}

// restoreParents gives dialogs back the window they belong to, unless river told
// swm about another. A dialog of one that closed belongs to that one's parent now,
// although river may have said it has none.
func (wm *WM) restoreParents() {
	parents := wm.persist.saved.Parents
	for _, w := range wm.windows {
		id := parents[w.id]
		if w.noParent && wm.windowWithID(id) != nil {
			continue // it's no longer a dialog of that one
		}
		for range parents {
			if wm.windowWithID(id) != nil {
				break
			}
			id = parents[id]
		}
		// The saved state may be older than what river told, so check for a loop.
		if p := wm.windowWithID(id); p != nil && !p.belongsTo(w) {
			w.parent = p
		}
	}
	wm.persist.saved.Parents = nil
}

// restoreWindows puts the windows the previous swm managed back where they were.
// They wait as new ones do (see manageNew).
func (wm *WM) restoreWindows() {
	if len(wm.outputs) == 0 || wm.awaitingNames() {
		return
	}
	for _, w := range wm.windows {
		if sw := wm.persist.saved.Windows[w.id]; w.new && w.id != "" && sw != nil {
			delete(wm.persist.saved.Windows, w.id)
			w.accept()
			wm.restoreWindow(w, sw)
		}
	}
}

func (wm *WM) restoreWindow(w *Window, sw *state.Window) {
	p := &wm.persist

	w.floating, w.weight, w.waiting, w.started = sw.Floating, sw.Weight, sw.Waiting, sw.Started
	w.float = layout.Rect{X: sw.Float.X, Y: sw.Float.Y, W: sw.Float.W, H: sw.Float.H}
	if _, ok := wm.cfg.Scratchpad(sw.Scratch); ok && wm.scratchWindow(sw.Scratch) == nil {
		w.scratch = sw.Scratch
	}
	wm.restack(w)
	w.tags, w.home = sw.Tags&allTags, sw.Home
	o := wm.outputNamed(sw.Output)
	if o != nil {
		o.attachBottom(w, w.tags)
		w.shiftFloat(p.areaOf(sw.Output, o.area), o.area)
		w.keepReachable(o.usable)
	} else {
		// Its monitor is gone: like a window from an unplugged monitor, it
		// goes onto the focused one's shown tags.
		o = wm.focusedOutput()
		w.leaveHome(sw.Output)
		w.parkedOn, p.moved = sw.Output, true
		if w.tags != 0 {
			w.tags = o.tags()
		}
		o.attachBottom(w, w.tags)
		w.shiftFloat(p.areaOf(sw.Output, o.area), o.area)
		w.keepInside(o.usable)
	}
	p.reorderLater(o)
	if sw.Fullscreen {
		w.setFullscreen(true)
	}
	wm.log.Debug("window restored", "id", w.id, "app_id", w.appID, "output", o.name, "tags", w.tags)
}

// areaOf returns the saved area of the output called name: where its windows'
// floating places are from. If it isn't known, as from an older state file,
// that's now, and the windows keep the place they have.
func (p *persist) areaOf(name string, now layout.Rect) layout.Rect {
	if so := p.outputs[name]; so != nil && so.Area.W > 0 {
		return layout.Rect(so.Area)
	}
	return now
}

// restack puts a restored window at its saved place in the stacking order,
// below the windows that are new to swm.
func (wm *WM) restack(w *Window) {
	stack := wm.persist.saved.Stack
	at := slices.Index(stack, w.id)
	i := slices.IndexFunc(wm.raised, func(r *Window) bool {
		j := slices.Index(stack, r.id)
		return j < 0 || j > at
	})
	if at < 0 || i < 0 {
		i = len(wm.raised)
	}
	wm.raised = slices.Insert(wm.raised, i, w)
}

// reorderLater has finishRestore put o's windows back in their saved order.
func (p *persist) reorderLater(o *Output) {
	if !slices.Contains(p.reorder, o) {
		p.reorder = append(p.reorder, o)
	}
}

// awaitingNames reports whether an output has yet to report its name.
func (wm *WM) awaitingNames() bool {
	return slices.ContainsFunc(wm.outputs, func(o *Output) bool {
		return o.name == "" && time.Since(o.added) < nameWait
	})
}

// finishRestore puts the layout and focus order of outputs that got
// restored windows back as saved, with windows that are new to swm first and
// those of a monitor that is gone last. The window that had the focus gets it.
func (wm *WM) finishRestore() {
	p := &wm.persist
	if (p.focus != "" || p.yielded != "") && len(wm.outputs) > 0 && !wm.awaitingNames() {
		if s := wm.primarySeat(); s != nil {
			if w := wm.visibleWindow(p.focus); w != nil {
				s.focused, s.output = w, w.output
			}
			s.yielded = wm.visibleWindow(p.yielded) // also if the other closed or is hidden now
		}
		p.focus, p.yielded = "", ""
	}
	for _, o := range p.reorder {
		so := p.outputs[o.name]
		if so == nil {
			so = new(state.Output) // a monitor that wasn't there before
		}
		p.sort(o.clients, so, func(so *state.Output) []string { return so.Clients })
		p.sort(o.focusOrder, so, func(so *state.Output) []string { return so.FocusOrder })
		for _, s := range wm.seats {
			for _, w := range []*Window{s.focused, s.yielded} {
				if w != nil && w.output == o {
					o.touch(w) // it may have been focused since
				}
			}
		}
		if p.moved {
			o.raiseLast()
		}
	}
	p.reorder, p.moved = p.reorder[:0], false
	for _, w := range wm.windows {
		if w.output != nil {
			w.parkedOn = ""
		}
	}
}

// visibleWindow returns the window with the given identifier, if it shows.
func (wm *WM) visibleWindow(id string) *Window {
	if w := wm.windowWithID(id); w != nil && w.visible() {
		return w
	}
	return nil
}

// windowWithID returns the window with the given identifier, if it's open.
func (wm *WM) windowWithID(id string) *Window {
	for _, w := range wm.windows {
		if id != "" && w.id == id {
			return w
		}
	}
	return nil
}

// sort orders ws by where their identifiers are in so's order; windows not in it
// go first, and those whose own monitor is gone last, in the order they had there.
func (p *persist) sort(ws []*Window, so *state.Output, order func(*state.Output) []string) {
	place := func(w *Window) int {
		if w.parkedOn == "" {
			return slices.Index(order(so), w.id)
		}
		last := len(order(so))
		if gone := p.outputs[w.parkedOn]; gone != nil {
			last += 1 + slices.Index(order(gone), w.id)
		}
		return last
	}
	slices.SortStableFunc(ws, func(a, b *Window) int { return place(a) - place(b) })
}

// saveState writes the state file if anything in it changed.
func (wm *WM) saveState() {
	p := &wm.persist
	if p.path == "" {
		return
	}
	st := state.New()
	st.Outputs = p.outputs
	if !wm.awaitingNames() { // until then, windows may be missing from them
		for _, o := range wm.outputs {
			if o.name != "" {
				st.Outputs[o.name] = o.snapshot()
			}
		}
	}
	for _, w := range wm.windows {
		if w.id == "" {
			continue
		}
		st.Opened = append(st.Opened, w.id)
		if w.fullscreenRequest || w.exitRequest {
			st.Requests[w.id] = w.fullscreenRequest // it waits for a monitor
		}
		if w.parent != nil {
			st.Parents[w.id] = w.parent.id
		}
		if sw := p.saved.Windows[w.id]; sw != nil {
			st.Windows[w.id] = sw // still waiting to be restored
			continue
		}
		output := w.parkedOn
		if w.output != nil {
			output = w.output.name
		}
		if output == "" {
			continue
		}
		st.Windows[w.id] = &state.Window{
			Output:     output,
			Tags:       w.tags,
			Floating:   w.floating,
			Float:      state.Rect{X: w.float.X, Y: w.float.Y, W: w.float.W, H: w.float.H},
			Weight:     w.weight,
			Fullscreen: w.fullscreen,
			Scratch:    w.scratch,
			Waiting:    w.waiting,
			Started:    w.started,
			Home:       w.home,
		}
	}
	for _, id := range p.saved.Stack {
		if p.saved.Windows[id] != nil {
			st.Stack = append(st.Stack, id) // still waiting to be restored
		}
	}
	for _, w := range wm.raised {
		st.Stack = append(st.Stack, w.id)
	}
	if s := wm.primarySeat(); s != nil {
		st.Focused, st.Yielded, st.FocusedOutput = p.focus, p.yielded, s.returnTo // not restored yet
		if st.Focused == "" && s.focused != nil {
			st.Focused = s.focused.id
		}
		if st.Yielded == "" && s.yielded != nil {
			st.Yielded = s.yielded.id
		}
		if st.FocusedOutput == "" && s.output != nil {
			st.FocusedOutput = s.output.name
		}
	}

	data, err := st.Encode()
	if err == nil && string(data) == string(p.written) {
		return
	}
	if err == nil {
		err = state.Write(p.path, data)
	}
	if err != nil {
		if err.Error() != p.writeErr {
			wm.log.Warn("save state", "err", err)
			p.writeErr = err.Error()
		}
		return
	}
	p.written, p.writeErr = data, ""
}

// forgetState removes the state file: the session is over, and nothing in
// it will be seen again.
func (wm *WM) forgetState() {
	if wm.persist.path != "" {
		_ = os.Remove(wm.persist.path)
		wm.persist.path = ""
	}
}

func (o *Output) snapshot() *state.Output {
	so := &state.Output{Area: state.Rect(o.area), Tagset: o.tagset, Seltags: o.seltags, Gap: o.gap}
	for _, t := range o.pertag {
		so.Tags = append(so.Tags, state.Tag{
			Layouts: [2]string{t.kinds[0].String(), t.kinds[1].String()},
			Sel:     t.sel,
			NMaster: t.nmaster,
			MFact:   t.mfact,
		})
	}
	for _, w := range o.clients {
		so.Clients = append(so.Clients, w.id)
	}
	for _, w := range o.focusOrder {
		so.FocusOrder = append(so.FocusOrder, w.id)
	}
	return so
}
