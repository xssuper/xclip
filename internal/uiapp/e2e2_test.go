package uiapp

import (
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

func TestE2ETagFlow(t *testing.T) {
	e := bootE2E(t)
	// Capture an entry, tag it, filter by tag, rename the tag, verify sync.
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "tag me please"})
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("entries = %d", len(e.a.main.Entries))
	}
	entry := e.a.main.Entries[0]
	_ = e.store.SetTags(entry.ID, []string{"proj"})
	_ = e.store.CreateTag("proj")
	// Filter by tag.
	rows, total, err := e.store.List(store.ListFilter{Tag: "proj", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("tag filter: total=%d rows=%d", total, len(rows))
	}
	// Rename the tag: entries follow.
	if err := e.store.RenameTag("proj", "project"); err != nil {
		t.Fatal(err)
	}
	rows, _, _ = e.store.List(store.ListFilter{Tag: "project", Limit: 10})
	if len(rows) != 1 {
		t.Fatalf("after rename: rows=%d", len(rows))
	}
	back, _ := e.store.Get(entry.ID)
	if len(back.Tags) != 1 || back.Tags[0] != "project" {
		t.Fatalf("entry tags after rename = %v", back.Tags)
	}
}

func TestE2EEmojiFlow(t *testing.T) {
	e := bootE2E(t)
	dir := e.a.DataDir
	m := NewEmojiPanelModel(e.store, dir)
	var inserted string
	m.Paste = func(content string) error { inserted = content; return nil }
	// Favourite an image, then copy an emoji.
	png := []byte("\x89PNG\r\n\x1a\ne2e-fav")
	p, err := m.AddFavorite(png, "png")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, dir) {
		t.Fatalf("favourite outside data dir: %s", p)
	}
	m.insert("😀")
	if inserted != "😀" {
		t.Fatalf("inserted = %q", inserted)
	}
	// The favourite survives a reload of the panel.
	m2 := NewEmojiPanelModel(e.store, dir)
	if len(m2.Favorites) != 1 || m2.Favorites[0] != p {
		t.Fatalf("reloaded favorites = %v", m2.Favorites)
	}
}

func TestE2EPrivacyFlow(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir + "/xclip.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fake := platwin.NewFake()
	fake.SourceOK = true
	p := fake.Platform()
	e := &e2eApp{a: &App{}, host: nil, fake: fake, dir: dir, store: s}
	e.a.Store = s
	e.a.Pipeline = &clipops.Pipeline{
		Store: s, DataDir: dir, Dedup: true, Persistent: true,
		Privacy: clipops.SensitiveInfo{Enabled: true, Kinds: []string{"password"}},
	}
	e.a.Plat = p
	e.a.DataDir = dir
	// Privacy on in the settings: boot re-applies them to the pipeline.
	if err := s.SetSettingForTest("app.privacy_protection", "true"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettingForTest("app.privacy_protection_kinds", "password"); err != nil {
		t.Fatal(err)
	}
	runHeadlessHost(t, e.a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "Abc123!@#"})
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("entries = %d", len(e.a.main.Entries))
	}
	entry := e.a.main.Entries[0]
	hasSensitive := false
	for _, tag := range entry.Tags {
		if tag == "sensitive" {
			hasSensitive = true
		}
	}
	if !hasSensitive {
		t.Fatalf("password entry tags = %v, want sensitive", entry.Tags)
	}
	// The list renders it (the row shows the tag through the detail/menu;
	// assert the stored tag and the preview).
	if entry.Preview != "Abc123!@#" {
		t.Fatalf("preview = %q", entry.Preview)
	}
}

func TestE2ESeqPasteFlow(t *testing.T) {
	e := bootE2E(t)
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "seq one"})
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "seq two"})
	if len(e.a.main.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(e.a.main.Entries))
	}
	// Queue both and paste in order; the echo of each write-back must not
	// create a third entry. The write-back goes through a fake writer that
	// brackets the write the way the app's writers do: the real clipboard is
	// shared with the app's own watcher, which holds it open and makes a
	// full-suite run fail with "Access is denied".
	clipops.WireClipboard(func(string) error {
		e.a.Watcher.MarkOwnWrite()
		e.a.Watcher.OwnWriteDone(true)
		return nil
	}, nil, nil, nil)
	q := &clipops.SeqQueue{IDs: []int64{e.a.main.Entries[1].ID, e.a.main.Entries[0].ID}}
	paster := &clipops.SeqPaster{Store: e.store, Plat: e.a.Plat}
	if !paster.PasteNext(q) || !paster.PasteNext(q) {
		t.Fatal("sequential paste failed")
	}
	if paster.PasteNext(q) {
		t.Fatal("queue not exhausted")
	}
	// Let any echo capture land, then count.
	time.Sleep(200 * time.Millisecond)
	e.a.main.Refresh()
	if len(e.a.main.Entries) != 2 {
		t.Fatalf("entries after sequential paste = %d, want 2 (no echo)", len(e.a.main.Entries))
	}
}

func TestE2EDetailFlow(t *testing.T) {
	e := bootE2E(t)
	e.capture(t, clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "detail flow entry"})
	if len(e.a.main.Entries) != 1 {
		t.Fatalf("entries = %d", len(e.a.main.Entries))
	}
	entry := e.a.main.Entries[0]
	// Select → note → tag → delete.
	e.a.main.SplitView = true
	e.a.wireDetail()
	e.a.main.Detail.Selected = &entry
	_ = e.store.SetNote(entry.ID, "e2e note")
	_ = e.store.SetTags(entry.ID, []string{"e2e"})
	back, _ := e.store.Get(entry.ID)
	if back.Note != "e2e note" || len(back.Tags) != 1 {
		t.Fatalf("detail mutations: note=%q tags=%v", back.Note, back.Tags)
	}
	// The pane renders the entry.
	page := ui.NewPage(ui.PageConfig{View: e.a.main.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Width: 960, Height: 560}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if !shows(driver, "detail flow entry") {
		t.Fatal("entry missing from the page")
	}
	// Delete through the model.
	e.a.main.DeleteEntry(back)
	e.a.main.Refresh()
	if len(e.a.main.Entries) != 0 {
		t.Fatalf("entries after delete = %d", len(e.a.main.Entries))
	}
	if !shows(driver, i18n.T("no_items")) {
		// The driver is stale after the delete; refresh it.
		driver2, err := app.NewDriver(ui.Configure(ui.NewPage(ui.PageConfig{View: e.a.main.Page}), app.Config{Width: 960, Height: 560}), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer driver2.Close()
		if !shows(driver2, i18n.T("no_items")) {
			t.Fatal("empty state missing after delete")
		}
	}
}
