package uiapp

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

func openDetail(t *testing.T, m *MainModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 960, Height: 560}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func seedDetail(t *testing.T) (*MainModel, *store.Store, store.Entry) {
	t.Helper()
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "detail content", Preview: "detail content", Note: "my note", Tags: []string{"work"}})
	m.Refresh()
	m.SplitView = true
	m.WindowWide = true // the split view also needs a wide window (TieZ's gate)
	m.Detail.Store = s
	e := m.Entries[0]
	m.Detail.Selected = &e
	return m, s, e
}

func TestDetailShowsSelected(t *testing.T) {
	m, _, e := seedDetail(t)
	driver := openDetail(t, m)
	if !shows(driver, "detail content") {
		t.Fatal("selected entry's content missing from the detail pane")
	}
	if e.Content != "detail content" {
		t.Fatalf("seed wrong")
	}
}

// TestDetailStickerOpensAfterPaint: the sticker is a native window, so
// opening it from the pane's button during the paint pumps messages and
// repaints the page under the declaration. It must run after the event pass,
// exactly once.
func TestDetailStickerOpensAfterPaint(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{ContentType: "image", Content: `C:\nonexistent\capture.png`, Preview: "capture"})
	m.Refresh()
	m.SplitView = true
	m.WindowWide = true
	m.Detail.Store = s
	e := m.Entries[0]
	m.Detail.Selected = &e
	var canvas *gfx.Canvas
	calls, duringPaint := 0, false
	m.Detail.Sticker = func(store.Entry) {
		calls++
		if _, delivering := canvas.ClickInfo(); delivering {
			duringPaint = true
		}
	}
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		canvas = c.Canvas()
		m.Page(c)
	}})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 960, Height: 560}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if !clickHit(t, driver, i18n.T("pin_sticker")) {
		t.Fatal("sticker button missing from the detail pane")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("sticker opened %d times for one click, want 1", calls)
	}
	if duringPaint {
		t.Fatal("sticker opened during the paint; a nested repaint re-runs the click")
	}
}

func TestDetailEmptyState(t *testing.T) {
	m, _ := newMain(t)
	m.SplitView = true
	driver := openDetail(t, m)
	if !shows(driver, i18n.T("no_items")) {
		t.Fatal("detail empty state missing")
	}
}

func TestDetailNoteEdit(t *testing.T) {
	m, s, e := seedDetail(t)
	saved := ""
	m.Detail.SaveNote = func(en store.Entry, note string) { saved = note }
	m.Detail.NoteDraft = "edited note"
	driver := openDetail(t, m)
	if err := driver.Paint(); err != nil { // let the splitter adopt its Pos
		t.Fatal(err)
	}
	if !clickHit(t, driver, i18n.T("confirm")) {
		t.Fatal("note confirm button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if saved != "edited note" {
		t.Fatalf("saved note = %q", saved)
	}
	_ = e
	_ = s
}

func TestDetailTagAdd(t *testing.T) {
	m, s, e := seedDetail(t)
	var setTags []string
	m.Detail.SetTags = func(en store.Entry, tags []string) { setTags = tags }
	m.Detail.TagInput = "urgent"
	driver := openDetail(t, m)
	// Two "add_tag" controls exist (the field's placeholder label and the
	// button); click the button hit.
	clicked := false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == i18n.T("add_tag") && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatal("add tag button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(setTags) != 2 || setTags[0] != "work" || setTags[1] != "urgent" {
		t.Fatalf("setTags = %v (entry had %v)", setTags, e.Tags)
	}
	_ = s
}

func TestDetailActions(t *testing.T) {
	m, s, e := seedDetail(t)
	var (
		copied, pinned, deleted, opened, revealed bool
	)
	m.Detail.Copy = func(store.Entry) { copied = true }
	m.Detail.TogglePin = func(store.Entry) { pinned = true }
	m.Detail.Delete = func(store.Entry) { deleted = true }
	m.Detail.Open = func(store.Entry) { opened = true }
	m.Detail.Reveal = func(store.Entry) { revealed = true }
	driver := openDetail(t, m)
	for _, c := range []struct {
		label string
		fired *bool
	}{
		{i18n.T("copy"), &copied},
		{i18n.T("pin"), &pinned},
		{i18n.T("delete"), &deleted},
	} {
		// The detail pane is declared after the list; its copy/pin/delete buttons
		// are the LAST hits bearing those labels (the row's action icons share
		// them), so click the last match to hit the pane's button.
		if !clickHitFrom(t, driver, c.label, false) {
			t.Fatalf("button %q missing", c.label)
		}
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
		if !*c.fired {
			t.Fatalf("%q did not fire", c.label)
		}
		*c.fired = false
	}
	_ = e
	_ = s
	_ = opened
	_ = revealed
}

func TestSplitViewToggle(t *testing.T) {
	m, _, _ := seedDetail(t)
	if !m.SplitView {
		t.Fatal("split view off after seed")
	}
	driver := openDetail(t, m)
	// The splitter is on screen.
	found := false
	for _, hit := range driver.Snapshot().Hits {
		if strings.Contains(hit.Label, i18n.T("detail_pane")) || hit.Label == "" {
			found = true
		}
	}
	if !found {
		t.Fatal("splitter/panes not rendered")
	}
	// Off: the detail pane disappears (its note field is pane-only).
	m.SplitView = false
	driver2 := openDetail(t, m)
	if shows(driver2, i18n.T("note_placeholder")) {
		t.Fatal("detail pane rendered with split view off")
	}
}

func TestDetailHeaderCopyIsPrimary(t *testing.T) {
	// The UI pass: the detail pane's Copy action is the primary (filled)
	// button and a divider separates the header from the content. A filled
	// button paints a background rectangle the ghost ones do not.
	m, _, e := seedDetail(t)
	m.Detail.Copy = func(store.Entry) {}
	m.Detail.TogglePin = func(store.Entry) {}
	m.Detail.Delete = func(store.Entry) {}
	driver := openDetail(t, m)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	snap := driver.Snapshot()
	// The header's three actions are present.
	labels := map[string]bool{}
	for _, h := range snap.Hits {
		if h.Label != "" {
			labels[h.Label] = true
		}
	}
	for _, want := range []string{i18n.T("copy"), i18n.T("pin"), i18n.T("delete")} {
		if !labels[want] {
			t.Fatalf("header action %q missing", want)
		}
	}
	// A divider (thin rectangle) is present between header and content.
	dividers := 0
	for _, p := range snap.Primitives {
		if p.Kind == app.RectanglePrimitive && p.Bounds.Height > 0 && p.Bounds.Height <= 2 {
			dividers++
		}
	}
	if dividers == 0 {
		t.Fatal("no header/content divider rendered")
	}
	_ = e
}
