package uiapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"xclip/internal/clipops"
	"xclip/internal/clipwatch"
	"xclip/internal/i18n"
	"xclip/internal/platwin"
	"xclip/internal/store"
)

// e2eApp boots the whole application against a test host with an in-memory
// store and a temp data directory, and returns the pieces the flows assert on.
type e2eApp struct {
	a     *App
	host  *testHost
	fake  *platwin.Fake
	dir   string
	store *store.Store
}

func bootE2E(t *testing.T) *e2eApp {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	fake := platwin.NewFake()
	fake.SourceName = "notepad.exe"
	fake.SourcePath = `C:\Windows\notepad.exe`
	fake.SourceOK = true
	p := fake.Platform()
	e := &e2eApp{a: &App{}, host: nil, fake: fake, dir: dir, store: s}
	e.a.Store = s
	e.a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	e.a.Plat = p
	e.a.DataDir = dir
	runHeadlessHost(t, e.a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	e.host = e.a.testHost.(*testHost)
	return e
}

// capture pushes clipboard state through the watcher and waits for the UI.
func (e *e2eApp) capture(t *testing.T, state clipwatch.ClipState) {
	t.Helper()
	before := len(e.a.main.Entries)
	e.a.Watcher.SetClipboard(func() clipwatch.ClipState { return state })
	e.a.Watcher.Trigger()
	// The watcher's worker delivers asynchronously: wait for the model to
	// change (or the store to gain a row) before asserting.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(e.a.main.Entries) != before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.a.main.Refresh()
}

// driver builds a headless driver over the main page (the e2e asserts on the
// rendered page, the same way mainpage_test does).
func (e *e2eApp) driver(t *testing.T) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: e.a.main.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func TestE2ECoreFlow(t *testing.T) {
	e := bootE2E(t)
	// 1. Text enters the clipboard.
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "e2e core content"})
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(e.a.main.Entries))
	}
	entry := e.a.main.Entries[0]
	if entry.Content != "e2e core content" || entry.SourceApp != "notepad.exe" {
		t.Fatalf("captured entry wrong: %+v", entry)
	}
	// 2. It shows in the list.
	driver := e.driver(t)
	if !shows(driver, "e2e core content") {
		t.Fatal("entry missing from the list")
	}
	// 3. Search filters.
	e.a.main.Search = "e2e core"
	e.a.main.Refresh()
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("search kept %d entries", len(e.a.main.Entries))
	}
	e.a.main.Search = "nonexistent-xyz"
	e.a.main.Refresh()
	if len(e.a.main.Entries) != 0 {
		t.Fatalf("non-matching search kept %d", len(e.a.main.Entries))
	}
	e.a.main.Search = ""
	e.a.main.Refresh()
	// 4. Click copies: the paste chain writes back and bumps.
	var wrote []string
	clipops.WireClipboard(
		func(text string) error { wrote = append(wrote, text); return nil },
		nil, nil, nil,
	)
	// The model's CopyEntry bumps once; Paste here is the write-back only.
	e.a.main.Paste = func(en store.Entry) error {
		return clipops.WriteClipboardForTest(en, false)
	}
	e.a.main.activate(0)
	if len(wrote) != 1 || wrote[0] != "e2e core content" {
		t.Fatalf("paste wrote %v", wrote)
	}
	back, err := e.store.Get(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.UseCount != 1 {
		t.Fatalf("use_count = %d after copy", back.UseCount)
	}
	// 5. Pin: survives a store reopen at the top.
	e.a.main.TogglePin(back)
	reopened, err := store.Open(filepath.Join(e.dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rows, _, err := reopened.List(store.ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !rows[0].IsPinned || rows[0].Content != "e2e core content" {
		t.Fatalf("reopened list wrong: %+v", rows)
	}
	// 6. Delete: empty state.
	e.a.main.Store = reopened
	e.a.main.Refresh()
	e.a.main.DeleteEntry(rows[0])
	e.a.main.Refresh()
	if len(e.a.main.Entries) != 0 {
		t.Fatalf("entries after delete = %d", len(e.a.main.Entries))
	}
	if !shows(e.driver(t), i18n.T("no_items")) {
		t.Fatal("empty state missing")
	}
	clipops.WireClipboard(nil, nil, nil, nil)
}

func TestE2EImageFlow(t *testing.T) {
	e := bootE2E(t)
	png := []byte("\x89PNG\r\n\x1a\ne2e-image-bytes")
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipImage, ImageBytes: png, ImagesExt: "png"})
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("entries = %d", len(e.a.main.Entries))
	}
	entry := e.a.main.Entries[0]
	if entry.ContentType != "image" {
		t.Fatalf("type = %q", entry.ContentType)
	}
	// Attachment on disk, content-addressed.
	name := filepath.Base(entry.Content)
	if !strings.HasPrefix(name, "img_") || !strings.HasSuffix(name, ".png") {
		t.Fatalf("attachment name = %q", name)
	}
	if _, err := os.Stat(entry.Content); err != nil {
		t.Fatalf("attachment missing: %v", err)
	}
	// Copy writes the same bytes back.
	var copied []byte
	clipops.WireClipboard(nil, nil, func(b []byte) error { copied = b; return nil }, nil)
	e.a.main.Paste = func(en store.Entry) error {
		return clipops.Paste(e.a.Plat, e.a.Store, en, false, false)
	}
	e.a.main.activate(0)
	if string(copied) != string(png) {
		t.Fatalf("copied bytes = %q", copied)
	}
	clipops.WireClipboard(nil, nil, nil, nil)
}

func TestE2EPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pipeline := &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: false}
	png := []byte("\x89PNG\r\n\x1a\nsession-e2e")
	entry, _, err := pipeline.Capture(clipops.CaptureInput{
		Kind: clipops.CaptureImage, ImageBytes: png, Timestamp: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionAtt := filepath.Join(store.SessionRoot(dir), "attachments")
	if !strings.HasPrefix(entry.Content, sessionAtt) {
		t.Fatalf("session image path = %q, want under %q", entry.Content, sessionAtt)
	}
	if _, err := os.Stat(entry.Content); err != nil {
		t.Fatalf("session attachment missing: %v", err)
	}
	// The entry is in the in-memory session history, not the DB.
	if len(pipeline.SessionEntries()) != 1 {
		t.Fatalf("session entries = %d", len(pipeline.SessionEntries()))
	}
	_, total, _ := s.List(store.ListFilter{Limit: 10})
	if total != 0 {
		t.Fatalf("session entry hit the DB: total=%d", total)
	}
	// Sweeping with the entry gone removes the orphan.
	if !pipeline.SessionDelete(entry.ID) {
		t.Fatal("session entry not deleted")
	}
	removed, err := pipeline.SweepSession([]string{})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(entry.Content); !os.IsNotExist(err) {
		t.Fatalf("orphan survived the sweep: %v", err)
	}
}

func TestE2EHideAfterCopy(t *testing.T) {
	e := bootE2E(t)
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "hide after copy"})
	var hidden bool
	e.a.main.HideAfterCopy = func() { hidden = true }
	clipops.WireClipboard(func(string) error { return nil }, nil, nil, nil)
	e.a.main.activate(0)
	if !hidden {
		t.Fatal("HideAfterCopy did not fire after activation")
	}
	clipops.WireClipboard(nil, nil, nil, nil)
}

func TestE2ESessionModeShowsEntries(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fake := platwin.NewFake()
	fake.SourceOK = true
	p := fake.Platform()
	e := &e2eApp{a: &App{}, host: nil, fake: fake, dir: dir, store: s}
	e.a.Store = s
	e.a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: false}
	e.a.Plat = p
	e.a.DataDir = dir
	// Persistence off in the settings too: boot re-applies them to the
	// pipeline, and the list must show session entries.
	if err := s.SettingSet("app.persistence", "false"); err != nil {
		t.Fatal(err)
	}
	runHeadlessHost(t, e.a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "session visible"})
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("session entries in list = %d, want 1", len(e.a.main.Entries))
	}
	if e.a.main.Entries[0].Content != "session visible" {
		t.Fatalf("session entry content = %q", e.a.main.Entries[0].Content)
	}
	if e.a.main.Entries[0].ID >= 0 {
		t.Fatalf("session entry id = %d, want negative", e.a.main.Entries[0].ID)
	}
}
