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

func TestEdgeTuckOnScaledDisplay(t *testing.T) {
	// A 1920×1080 display at 150%: the window's frame is in logical pixels
	// (1280×720), the monitor in device pixels. Without the conversion the
	// right edge never reaches the screen's right and DockRight never fires.
	mon := app.Monitor{X: 0, Y: 0, Width: 1920, Height: 1080, Scale: 1.5}
	cases := []struct {
		frame gfx.Rect
		want  dockEdge
		name  string
	}{
		{gfx.Rect{X: 878, Y: 0, Width: 400, Height: 600}, DockRight, "tucked right (3 device px visible)"},
		{gfx.Rect{X: -398, Y: 0, Width: 400, Height: 600}, DockLeft, "tucked left"},
		{gfx.Rect{X: 0, Y: -598, Width: 400, Height: 600}, DockTop, "tucked top"},
		{gfx.Rect{X: 400, Y: 200, Width: 400, Height: 400}, DockNone, "mid-screen"},
		{gfx.Rect{X: 0, Y: 0, Width: 1280, Height: 720}, DockNone, "full screen is not a tuck"},
	}
	for _, c := range cases {
		if got := edgeTuck(c.frame, mon, 10); got != c.want {
			t.Errorf("%s: edgeTuck(%v) = %v, want %v", c.name, c.frame, got, c.want)
		}
	}
}

func TestMonitorAtUsesDisplayScale(t *testing.T) {
	// Two displays at 200%: a logical centre of 1000 is device pixel 2000, which
	// lies on the SECOND display — comparing the logical point with device
	// bounds would call it the primary.
	primary := app.Monitor{X: 0, Y: 0, Width: 1920, Height: 1080, Scale: 2, Primary: true}
	second := app.Monitor{X: 1920, Y: 0, Width: 1920, Height: 1080, Scale: 2}
	mons := []app.Monitor{primary, second}
	if got, ok := monitorAt(mons, 1000, 300); !ok || got != second {
		t.Fatalf("monitorAt(1000,300) = %+v, want the second display", got)
	}
	if got, _ := monitorAt(mons, 500, 300); got != primary {
		t.Fatalf("monitorAt(500,300) = %+v, want the primary", got)
	}
	// Nothing contains the point: the primary stands in.
	if got, _ := monitorAt(mons, -5000, -5000); got != primary {
		t.Fatalf("monitorAt off-screen = %+v, want the primary", got)
	}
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
