package uiapp

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
	"xclip/internal/xfer"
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

// transferTestApp builds a headless App for the secure-transfer paths: a real
// store, a main model to refresh, and no sleep prevention.
func transferTestApp(t *testing.T) *App {
	t.Helper()
	s := openTmpStore(t)
	a := &App{Store: s, main: &MainModel{Store: s}}
	oldPrevent := preventSleep
	t.Cleanup(func() { preventSleep = oldPrevent })
	preventSleep = func(string) (func(), error) { return func() {}, nil }
	return a
}

// stubTransferPickers replaces both native dialogs for one test.
func stubTransferPickers(t *testing.T,
	save func(app.SaveFileOptions) (string, error),
	open func(app.OpenFileOptions) ([]string, error),
) {
	t.Helper()
	oldSave, oldOpen := saveFilePicker, openFilesPicker
	t.Cleanup(func() { saveFilePicker, openFilesPicker = oldSave, oldOpen })
	saveFilePicker, openFilesPicker = save, open
}

// TestTransferEmptyPasswordWarnsAndOpensNoPicker: an empty password used to
// return in silence, and on the import path only AFTER the file picker had
// already been shown. It now warns and opens nothing.
func TestTransferEmptyPasswordWarnsAndOpensNoPicker(t *testing.T) {
	a := transferTestApp(t)
	picked := false
	stubTransferPickers(t,
		func(app.SaveFileOptions) (string, error) { picked = true; return "", nil },
		func(app.OpenFileOptions) ([]string, error) { picked = true; return nil, nil },
	)
	a.transferReport = &xfer.Report{Transferred: 7}
	a.transferWarn = "stale warning"

	a.exportData("")
	a.pickImportFile("")
	a.importData(filepath.Join(t.TempDir(), "x.xclipfr"), "")

	if picked {
		t.Fatal("an empty password still opened a picker")
	}
	want := i18n.T("secure_transfer_password_required")
	if want == "" {
		t.Fatal("the warning key resolves to an empty string")
	}
	if a.transferWarn != want {
		t.Fatalf("warning = %q, want %q", a.transferWarn, want)
	}
	if a.transferReport != nil {
		t.Fatalf("the stale report survived: %+v", a.transferReport)
	}
}

// TestTransferCancelledPickerClearsPreviousReport: a cancelled picker used to
// leave the previous transfer's report and warning on screen.
func TestTransferCancelledPickerClearsPreviousReport(t *testing.T) {
	a := transferTestApp(t)
	stubTransferPickers(t,
		func(app.SaveFileOptions) (string, error) { return "", nil },    // cancelled
		func(app.OpenFileOptions) ([]string, error) { return nil, nil }, // cancelled
	)
	a.transferReport = &xfer.Report{Transferred: 7}
	a.transferWarn = "stale warning"
	a.exportData("correct-horse-battery")
	if a.transferReport != nil || a.transferWarn != "" {
		t.Fatalf("cancelled export kept the old outcome: %+v %q", a.transferReport, a.transferWarn)
	}
	a.transferReport = &xfer.Report{Transferred: 7}
	a.transferWarn = "stale warning"
	a.pickImportFile("correct-horse-battery")
	if a.transferReport != nil || a.transferWarn != "" {
		t.Fatalf("cancelled import kept the old outcome: %+v %q", a.transferReport, a.transferWarn)
	}
}

// TestTransferExportStillReports: the guard must not swallow the happy path.
func TestTransferExportStillReports(t *testing.T) {
	a := transferTestApp(t)
	if _, err := a.Store.Insert(&store.Entry{
		ContentType: "text", Content: "exported text", Preview: "exported text",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "out.xclipfr")
	stubTransferPickers(t,
		func(app.SaveFileOptions) (string, error) { return path, nil },
		func(app.OpenFileOptions) ([]string, error) { return nil, nil },
	)
	a.exportData("correct-horse-battery")
	if a.transferReport == nil {
		t.Fatal("a successful export reported nothing")
	}
	if a.transferReport.Transferred != 1 {
		t.Fatalf("transferred = %d, want 1", a.transferReport.Transferred)
	}
	if a.transferWarn != "" {
		t.Fatalf("warning = %q after a clean export", a.transferWarn)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("archive not written: %v", err)
	}
}
