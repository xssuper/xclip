package uiapp

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// dockEdge is the screen edge a window is tucked into (XClip's CURRENT_DOCK:
// 0 none, 1 top, 2 left, 3 right).
type dockEdge int

const (
	DockNone dockEdge = iota
	DockTop
	DockLeft
	DockRight
)

// dockSlack is how far past a screen edge a window may sit and still count as
// tucked (XClip's offscreen_tuck_edge slack, 10 pixels).
const dockSlack = 10

// dockWindow is the slice of *app.Window the dock drives: hide/show, the
// state flags, and the monitor list. *app.Window satisfies it; tests inject a
// recorder.
type dockWindow interface {
	Hide()
	Show()
	Hidden() bool
	Maximized() bool
	Minimized() bool
	Monitors() ([]app.Monitor, error)
}

// edgeTuck reports which edge `frame` is tucked into on `mon`: the frame's
// right edge past the screen's left (a left tuck), its left edge past the
// screen's right (a right tuck), or its bottom past the screen's top (a top
// tuck), each within `slack` pixels. A frame fully on screen, or one whose
// span covers the screen (a maximised window), is DockNone. Ported from
// XClip's offscreen_tuck_edge (setup.rs).
func edgeTuck(frame gfx.Rect, mon app.Monitor, slack int) dockEdge {
	left := frame.X
	right := frame.X + frame.Width
	bottom := frame.Y + frame.Height
	monLeft := float32(mon.X)
	monRight := float32(mon.X + mon.Width)
	monTop := float32(mon.Y)
	slackF := float32(slack)
	// A frame spanning (nearly) the whole screen is maximised, not tucked.
	if left <= monLeft+slackF && right >= monRight-slackF {
		return DockNone
	}
	// An edge within slack of a screen edge reads as tucked into it (XClip's
	// infer_edge_dock_from_geometry: a window by the left edge docks left).
	// The top check comes first: a frame tucked off the top also sits at the
	// left edge (x=0), and the top tuck is the more specific reading.
	switch {
	case bottom <= monTop+slackF:
		return DockTop // pushed off the top edge
	case left <= monLeft+slackF:
		return DockLeft
	case right >= monRight-slackF:
		return DockRight
	}
	return DockNone
}

// onFrameChanged is Config.OnFrameChange: while edge docking is on and the
// window is neither maximised nor minimised, a frame tucked past a screen
// edge hides the window (XClip's adopt_offscreen_tuck); a frame back on screen
// shows it and clears the dock (expand_from_edge_dock's reveal). Without
// *app.Window.MoveTo (viva gap #3, Ruling #27) the tuck is a hide-in-place:
// the window stays where the user left it and Show reveals it there.
// wideLayoutMinWidth is the window width at which the main window switches to
// the two-column split (TieZ's WIDE_LAYOUT_MIN_WIDTH).
const wideLayoutMinWidth = 550

func (a *App) onFrameChanged(frame gfx.Rect) {
	// The split view is conditional on the window being wide (TieZ's
	// useSplitView): track it here so a narrow window gets the full-width list.
	if a.main != nil {
		wide := frame.Width >= wideLayoutMinWidth
		if a.main.WindowWide != wide {
			a.main.WindowWide = wide
			a.invalidate()
		}
	}
	if a.settings == nil || !a.settings.EdgeDocking {
		return
	}
	w := a.dockWindow
	if w == nil {
		w = a.dockWindowAsDock()
	}
	if w == nil || w.Maximized() || w.Minimized() {
		return
	}
	mon, ok := a.currentMonitor(w)
	if !ok {
		return
	}
	edge := edgeTuck(frame, mon, dockSlack)
	if edge != DockNone {
		if a.docked != edge {
			a.docked = edge
		}
		if !w.Hidden() {
			w.Hide()
		}
		return
	}
	// Back on screen: reveal and clear.
	if a.docked != DockNone || w.Hidden() {
		a.docked = DockNone
		if w.Hidden() {
			w.Show()
		}
	}
}

// dockWindowAsDock adapts the app's main window to dockWindow (nil when the
// app has no window yet, as in the headless tests).
func (a *App) dockWindowAsDock() dockWindow {
	if a.window == nil {
		return nil
	}
	return a.window
}

// currentMonitor returns the monitor the window's frame sits on (the first
// monitor whose bounds contain the frame's centre, falling back to the
// primary).
func (a *App) currentMonitor(w dockWindow) (app.Monitor, bool) {
	mons, err := w.Monitors()
	if err != nil || len(mons) == 0 {
		return app.Monitor{}, false
	}
	cx, cy := a.frameCenter()
	for _, m := range mons {
		if cx >= float32(m.X) && cx < float32(m.X+m.Width) && cy >= float32(m.Y) && cy < float32(m.Y+m.Height) {
			return m, true
		}
	}
	for _, m := range mons {
		if m.Primary {
			return m, true
		}
	}
	return mons[0], true
}

// frameCenter is the main window's content-rectangle centre; zero when the
// window cannot say (tests).
func (a *App) frameCenter() (float32, float32) {
	if a.window == nil {
		return 0, 0
	}
	if r, ok := a.window.Frame(); ok {
		return r.X + r.Width/2, r.Y + r.Height/2
	}
	return 0, 0
}
