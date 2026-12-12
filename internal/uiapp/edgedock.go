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

// monitorScale is a monitor's device pixels per logical pixel; one that does
// not report a scale counts as 1.
func monitorScale(mon app.Monitor) float32 {
	if mon.Scale <= 0 {
		return 1
	}
	return mon.Scale
}

// edgeTuck reports which edge `frame` is tucked into on `mon`: a frame whose
// left edge sits within `slack` pixels of the screen's left edge docks left,
// one whose right edge sits that close to the screen's right docks right, and
// one whose bottom sits that close to the screen's top docks top (XClip's
// infer_edge_dock_from_geometry: a window by the left edge docks left, and a
// window pushed off the top is read as a top tuck, the more specific reading).
// A frame fully on screen away from the edges, or one whose span covers the
// screen (a maximised window), is DockNone. Ported from XClip's
// offscreen_tuck_edge (setup.rs).
//
// The frame is in logical pixels and the monitor in device pixels of the
// virtual screen, so the frame is converted with the display's scale first:
// without it no edge of a 125%/150%/200% display ever reads as tucked.
func edgeTuck(frame gfx.Rect, mon app.Monitor, slack int) dockEdge {
	s := monitorScale(mon)
	left := frame.X * s
	right := (frame.X + frame.Width) * s
	bottom := (frame.Y + frame.Height) * s
	monLeft := float32(mon.X)
	monRight := float32(mon.X + mon.Width)
	monTop := float32(mon.Y)
	slackF := float32(slack) * s
	// A frame spanning (nearly) the whole screen is maximised, not tucked.
	if left <= monLeft+slackF && right >= monRight-slackF {
		return DockNone
	}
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
	return monitorAt(mons, cx, cy)
}

// monitorAt returns the monitor whose bounds contain the point (cx, cy), given
// in the logical pixels Window.Frame reports; the primary display stands in
// when none contains it. On a desktop whose displays have different scales
// more than one can contain the same logical point (the frame alone does not
// say which scale it is in); the first in the list, the primary first, stands.
func monitorAt(mons []app.Monitor, cx, cy float32) (app.Monitor, bool) {
	if len(mons) == 0 {
		return app.Monitor{}, false
	}
	for _, m := range mons {
		// The centre is in logical pixels, the monitor in device pixels: the
		// display's scale converts it (see edgeTuck).
		s := monitorScale(m)
		x, y := cx*s, cy*s
		if x >= float32(m.X) && x < float32(m.X+m.Width) && y >= float32(m.Y) && y < float32(m.Y+m.Height) {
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
