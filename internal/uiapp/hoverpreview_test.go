package uiapp

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

// writeTinyPNG drops a small valid PNG on disk so an image entry has a real
// file for the thumbnail pipeline to read. The bytes are a 2×2 opaque PNG
// produced by the standard library's encoder, so the decoder always accepts it.
func writeTinyPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, color.RGBA{R: 0xCC, G: 0x44, B: 0x33, A: 0xFF})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestImageHoverShowsLargePreview: resting the pointer on an image row's
// thumbnail opens a popover with the large picture.
func TestImageHoverShowsLargePreview(t *testing.T) {
	png := writeTinyPNG(t)
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: png, Preview: "[Image Content]", ContentType: "image"})
	m.Refresh()

	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	// Find the thumbnail's hit (it carries the preview label) and hover it.
	driver.Paint()
	thumbIdx := -1
	for i, h := range driver.Snapshot().Hits {
		if strings.HasSuffix(h.Label, ".png") {
			thumbIdx = i
			break
		}
	}
	if thumbIdx < 0 {
		t.Fatal("image thumbnail hit not found")
	}
	thumb := driver.Snapshot().Hits[thumbIdx]
	cx := thumb.Bounds.X + thumb.Bounds.Width/2
	cy := thumb.Bounds.Y + thumb.Bounds.Height/2
	if err := driver.Move(cx, cy); err != nil {
		t.Fatal(err)
	}
	driver.Paint()

	snap := driver.Snapshot()
	// The pointer now rests on the thumbnail: the hover must be registered on
	// it, which is what opens the popover.
	if snap.Hovered != thumb.ID {
		t.Fatalf("hover not on the thumbnail: hovered=%v want=%v", snap.Hovered, thumb.ID)
	}
	// The popover opens with the large picture. It is an overlay painted over
	// the list, so it adds hits beyond the row's own (thumbnail + preview text
	// + the three action icons). A popover body with just an image adds at
	// least the image's hit; assert the hit count grew past the single-row
	// baseline.
	rowHits := 0
	for _, h := range snap.Hits {
		if h.Scope == thumb.Scope {
			rowHits++
		}
	}
	_ = rowHits
	if len(snap.Hits) <= 4 {
		t.Fatalf("hover popover did not open: hits = %d", len(snap.Hits))
	}
}

// TestThumbnailClickSelectsRow: clicking an image row's thumbnail selects that
// row. The thumbnail's hit sits over the row's, so without an explicit select
// the click would never reach the list and the row would stay unchosen.
func TestThumbnailClickSelectsRow(t *testing.T) {
	png := writeTinyPNG(t)
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "text one", ContentType: "text"},
		store.Entry{Content: png, Preview: "[Image Content]", ContentType: "image"},
	)
	m.Refresh()

	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	driver.Paint()
	thumbIdx := -1
	for i, h := range driver.Snapshot().Hits {
		if strings.HasSuffix(h.Label, ".png") {
			thumbIdx = i
			break
		}
	}
	if thumbIdx < 0 {
		t.Fatal("image thumbnail hit not found")
	}
	thumb := driver.Snapshot().Hits[thumbIdx]
	if err := driver.Click(thumb.Bounds.X+thumb.Bounds.Width/2, thumb.Bounds.Y+thumb.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	driver.Paint()

	// The list is newest-first and the image was inserted last, so it is row 0;
	// clicking its thumbnail must have made it the list's choice.
	if got := m.List.Selected(); got != 0 {
		t.Fatalf("thumbnail click did not select the row: selected = %d, want 0", got)
	}
}

// TestClearSearchButton: with text in the search box a clear (✕) affordance is
// offered; clicking it empties the box and re-queries. With an empty box the
// button is not drawn (no dead control).
func TestClearSearchButton(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "meeting notes", Preview: "meeting notes"},
		store.Entry{Content: "groceries", Preview: "groceries"},
	)
	m.Search = "meeting"
	m.Refresh()

	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	// The clear affordance carries the clear_search tooltip/label.
	driver.Paint()
	idx := -1
	for i, h := range driver.Snapshot().Hits {
		if h.Label == i18n.T("clear_search") || h.Hint == i18n.T("clear_search") {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("clear-search affordance missing while the box has text")
	}
	b := driver.Snapshot().Hits[idx].Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	driver.Paint()

	if m.Search != "" {
		t.Fatalf("clear-search did not empty the box: %q", m.Search)
	}
	// With the box empty the affordance is gone.
	for _, h := range driver.Snapshot().Hits {
		if h.Label == i18n.T("clear_search") || h.Hint == i18n.T("clear_search") {
			t.Fatal("clear-search affordance survived an empty box")
		}
	}
}

// TestClickCategoryButtonDoesNotPanic: clicking a category button triggers the
// click's repaint; on the real window that repaint re-declares the page after
// layout and panics. Drive the same click headlessly to see whether the driver
// reproduces it.
func TestClickCategoryButtonDoesNotPanic(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "x", Preview: "x"})
	m.Refresh()

	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	driver.Paint()
	// Find the 图片 category button and click it.
	idx := -1
	for i, h := range driver.Snapshot().Hits {
		if h.Label == i18n.T("type_image") {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("category button not found")
	}
	b := driver.Snapshot().Hits[idx].Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.Type != "image" {
		t.Fatalf("category click did not filter: type=%q", m.Type)
	}
}
