package uiapp

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func TestEdgeTuck(t *testing.T) {
	// A 1920-wide screen at the origin; a 400-wide, 600-tall window.
	mon := dockTestMonitor(0, 0, 1920, 1080)
	cases := []struct {
		frame gfx.Rect
		want  dockEdge
		name  string
	}{
		{gfx.Rect{X: 0, Y: 0, Width: 400, Height: 600}, DockLeft, "left edge, fully on screen"},
		{gfx.Rect{X: 1520, Y: 0, Width: 400, Height: 600}, DockRight, "right edge"},
		{gfx.Rect{X: 0, Y: 0, Width: 1920, Height: 600}, DockNone, "full width is not a tuck"},
		{gfx.Rect{X: -397, Y: 0, Width: 400, Height: 600}, DockLeft, "tucked left (3px visible)"},
		{gfx.Rect{X: 1917, Y: 0, Width: 400, Height: 600}, DockRight, "tucked right (3px visible)"},
		{gfx.Rect{X: 500, Y: 300, Width: 400, Height: 600}, DockNone, "mid-screen"},
		{gfx.Rect{X: 0, Y: -597, Width: 400, Height: 600}, DockTop, "tucked top"},
	}
	for _, c := range cases {
		if got := edgeTuck(c.frame, mon, 10); got != c.want {
			t.Errorf("%s: edgeTuck(%v) = %v, want %v", c.name, c.frame, got, c.want)
		}
	}
}

func dockTestMonitor(x, y, w, h int) app.Monitor {
	return app.Monitor{X: x, Y: y, Width: w, Height: h}
}

// fakeDockWindow records Hide/Show and reports the dock state, standing in
// for *app.Window in the onFrameChanged test.
type fakeDockWindow struct {
	hidden    bool
	maximized bool
	minimized bool
	monitors  []app.Monitor
	hideCalls int
	showCalls int
}

func (w *fakeDockWindow) Hide()           { w.hidden = true; w.hideCalls++ }
func (w *fakeDockWindow) Show()           { w.hidden = false; w.showCalls++ }
func (w *fakeDockWindow) Hidden() bool    { return w.hidden }
func (w *fakeDockWindow) Maximized() bool { return w.maximized }
func (w *fakeDockWindow) Minimized() bool { return w.minimized }
func (w *fakeDockWindow) Monitors() ([]app.Monitor, error) {
	return w.monitors, nil
}

func TestOnFrameChangedTogglesDock(t *testing.T) {
	mon := app.Monitor{X: 0, Y: 0, Width: 1920, Height: 1080}
	w := &fakeDockWindow{monitors: []app.Monitor{mon}}
	a := &App{}
	a.settings = &Settings{EdgeDocking: true}
	a.dockWindow = w

	// A frame tucked at the left edge → hidden.
	a.onFrameChanged(gfx.Rect{X: -397, Y: 0, Width: 400, Height: 600})
	if !w.hidden {
		t.Fatal("tucked frame did not hide the window")
	}
	if a.docked != DockLeft {
		t.Fatalf("docked = %v, want DockLeft", a.docked)
	}

	// A frame back mid-screen → shown, dock cleared.
	a.onFrameChanged(gfx.Rect{X: 500, Y: 300, Width: 400, Height: 600})
	if w.hidden {
		t.Fatal("untucked frame did not show the window")
	}
	if a.docked != DockNone {
		t.Fatalf("docked = %v after untuck, want DockNone", a.docked)
	}

	// EdgeDocking off → frames never touch the window.
	a2 := &App{}
	a2.settings = &Settings{EdgeDocking: false}
	w2 := &fakeDockWindow{monitors: []app.Monitor{mon}}
	a2.dockWindow = w2
	a2.onFrameChanged(gfx.Rect{X: -397, Y: 0, Width: 400, Height: 600})
	if w2.hideCalls != 0 || w2.showCalls != 0 {
		t.Fatalf("docking off but window touched: hide=%d show=%d", w2.hideCalls, w2.showCalls)
	}

	// Maximized → reports suppressed, no dock change.
	a3 := &App{}
	a3.settings = &Settings{EdgeDocking: true}
	w3 := &fakeDockWindow{monitors: []app.Monitor{mon}, maximized: true}
	a3.dockWindow = w3
	a3.onFrameChanged(gfx.Rect{X: -397, Y: 0, Width: 400, Height: 600})
	if w3.hideCalls != 0 {
		t.Fatal("maximized window should not dock")
	}
}
