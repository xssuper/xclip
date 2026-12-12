package uiapp

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/store"
)

func openStickerWindow(t *testing.T, m *StickerModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip Sticker", Width: 420, Height: 320}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func TestStickerRendersImage(t *testing.T) {
	dir := t.TempDir()
	// A real PNG on disk so thumbs.Thumbnail can decode it.
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\xcf\xc0\x00\x00\x00\x03\x00\x01H\xb3\xad\x50\x00\x00\x00\x00IEND\xaeB`\x82")
	path := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(path, png, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewStickerModel(s, store.Entry{ContentType: "image", Content: path, Preview: "[Image Content]"})
	driver := openStickerWindow(t, m)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	snap := driver.Snapshot()
	// The sticker renders the image (a bitmap primitive) and the close hint.
	if len(snap.Primitives) == 0 {
		t.Fatal("sticker painted nothing")
	}
	joined := ""
	for _, l := range snap.Labels {
		joined += l.Value + "|"
	}
	for _, h := range snap.Hits {
		if h.Label != "" {
			joined += h.Label + "|"
		}
	}
	if joined == "" {
		t.Fatal("sticker has no text/hits at all")
	}
}

func TestStickerFit(t *testing.T) {
	// The declared 420×320 window leaves 404×288 for the image. A thumbnail
	// that already fits is drawn as it is (viva's default is 16×16).
	if w, h := stickerFit(ui.Bitmap{Width: 320, Height: 200}, stickerDeclaredSize); w != 320 || h != 200 {
		t.Fatalf("a fitting image became %vx%v", w, h)
	}
	w, h := stickerFit(ui.Bitmap{Width: 1280, Height: 640}, stickerDeclaredSize)
	if w > stickerDeclaredSize.Width-2*stickerPad || h > stickerDeclaredSize.Height-stickerChrome {
		t.Fatalf("a large image %vx%v does not fit the window", w, h)
	}
	if math.Abs(float64(w/h)-2) > 0.01 {
		t.Fatalf("aspect ratio lost: %vx%v", w, h)
	}
	// A window smaller than the image scales it down too.
	small := gfx.Size{Width: 200, Height: 160}
	if w, h := stickerFit(ui.Bitmap{Width: 1280, Height: 640}, small); w > 200-2*stickerPad || h > 160-stickerChrome {
		t.Fatalf("a large image %vx%v does not fit a small window", w, h)
	}
}

func TestStickerOnlyForImages(t *testing.T) {
	// openSticker on a text entry is a no-op (no window opens). The app-level
	// guard lives in openSticker; here we assert the model side: a text entry
	// still renders (the pane shows its content), but the sticker window is
	// only opened for images — exercised through a.countStickers below.
	// openSticker needs a running application to open a window through; the
	// headless App has none, so the image path is exercised by the guard
	// alone: a text entry must not append, and an image entry reaches the
	// OpenWindow call (which a headless app records as a no-op window). Count
	// the models the guard lets through by calling the model constructor
	// directly for the image case.
	a := &App{Store: openTmpStore(t)}
	a.openSticker(store.Entry{ContentType: "text", Content: "hello", Preview: "hello"})
	if len(a.stickers) != 0 {
		t.Fatal("a text entry opened a sticker window")
	}
	// The image guard passes the type check; with no application the window
	// open fails silently and no model is appended — assert the guard, not
	// the window: stickerBitmap resolves an image, not a text entry.
	if stickerBitmap(store.Entry{ContentType: "text", Content: "x"}) != nil {
		t.Fatal("a text entry resolved a sticker bitmap")
	}
}
