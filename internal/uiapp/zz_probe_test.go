package uiapp

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/store"
)

// Probe A: does the emoji panel offer a way to ADD a favourite (AddFavorite
// has no UI caller), or remove one (favoritesPage renders "🖼" buttons only)?
func TestProbeFavUI(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open("")
	m := NewEmojiPanelModel(s, dir)
	if _, err := m.AddFavorite([]byte("\x89PNG\r\n\x1a\nx"), "png"); err != nil {
		t.Fatal(err)
	}
	m.Tab = "favorites"
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "E", Width: 560, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, hit := range driver.Snapshot().Hits {
		t.Logf("FAV HIT label=%q isLabel=%v", hit.Label, hit.IsLabel)
	}
}

// Probe B: kinds row — paint, click the "手机号" switch, paint, reload settings.
func TestProbeKindsClick(t *testing.T) {
	s, _ := store.Open("")
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "S", Width: 640, Height: 2400}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// Click the phone switch (label 手机号, not a label hit).
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "手机号" && !hit.IsLabel {
			if err := driver.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	t.Logf("kinds in model after click: %v", m.Store.PrivacyKinds)
	m.persist()
	back := LoadSettings(s)
	t.Logf("kinds after persist+reload: %v", back.PrivacyKinds)
	// And a second paint (stability):
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	t.Logf("kinds model after 2nd paint: %v; declared?", m.Store.PrivacyKinds)
}

// Probe C: after-paste policies on the row-activation path (CopyEntry).
func TestProbeRowPastePolicy(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "policy", Preview: "policy", Timestamp: 1, CreatedAt: 1, SortAt: 1})
	m.Refresh()
	m.Settings = &Settings{DeleteAfterPaste: true}
	// simulate a row activation with a wired Paste (the app's path):
	called := false
	m.Paste = func(e store.Entry) error { called = true; return nil }
	m.activate(0)
	t.Logf("PROBE row activation: Paste called=%v entry still in store=%v", called, func() bool { _, err := s.Get(m.Entries[0].ID); return err == nil }())
}
