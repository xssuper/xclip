package uiapp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/i18n"
	"tiez/internal/store"
)

func openEmojiPanel(t *testing.T, m *EmojiPanelModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "Emoji", Width: 560, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func TestEmojiPanelRenders(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewEmojiPanelModel(s, t.TempDir())
	driver := openEmojiPanel(t, m)
	joined := labelValues(driver.Snapshot())
	has := false
	for _, v := range joined {
		if v == "😀" {
			has = true
		}
	}
	if !has {
		t.Fatal("emoji grid missing 😀")
	}
}

func TestEmojiPanelCopies(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewEmojiPanelModel(s, t.TempDir())
	var inserted string
	m.Paste = func(content string) error { inserted = content; return nil }
	driver := openEmojiPanel(t, m)
	// Click the 😀 button.
	found := false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "😀" && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("😀 button not clickable")
	}
	if inserted != "😀" {
		t.Fatalf("inserted = %q", inserted)
	}
}

func TestEmojiSearchFilters(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewEmojiPanelModel(s, t.TempDir())
	m.Query = "Grinning"
	driver := openEmojiPanel(t, m)
	joined := labelValues(driver.Snapshot())
	hasSmile, hasOther := false, false
	for _, v := range joined {
		if v == "😀" {
			hasSmile = true
		}
		if v == "😡" {
			hasOther = true
		}
	}
	if !hasSmile {
		t.Fatal("matching emoji missing")
	}
	if hasOther {
		t.Fatal("non-matching emoji survived the search")
	}
}

func TestFavoriteAddDedup(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewEmojiPanelModel(s, dir)
	png := []byte("\x89PNG\r\n\x1a\nfav-pixel")
	p1, err := m.AddFavorite(png, "png")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := m.AddFavorite(png, "png")
	if err != nil {
		t.Fatal(err)
	}
	if p1 != p2 {
		t.Fatalf("duplicate favourite wrote two files: %s %s", p1, p2)
	}
	if filepath.Base(p1)[:4] != "fav_" {
		t.Fatalf("favourite name = %q", filepath.Base(p1))
	}
	if _, err := os.Stat(p1); err != nil {
		t.Fatalf("favourite file missing: %v", err)
	}
	// Settings recorded it.
	st := LoadSettings(s)
	if len(st.EmojiFavorites) != 1 || st.EmojiFavorites[0] != p1 {
		t.Fatalf("settings favorites = %v", st.EmojiFavorites)
	}
	// Same bytes again: still one file, one entry.
	if _, err := m.AddFavorite(png, "png"); err != nil {
		t.Fatal(err)
	}
	if len(m.Favorites) != 1 {
		t.Fatalf("favorites = %d, want 1", len(m.Favorites))
	}
}

func TestFavoriteRemoveDeletesFile(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewEmojiPanelModel(s, dir)
	p, err := m.AddFavorite([]byte("\x89PNG\r\n\x1a\nx"), "png")
	if err != nil {
		t.Fatal(err)
	}
	m.RemoveFavorite(p)
	if len(m.Favorites) != 0 {
		t.Fatalf("favorites = %v", m.Favorites)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("favourite file survived removal: %v", err)
	}
}

func TestFavoritesTabRenders(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewEmojiPanelModel(s, dir)
	m.Tab = "favorites"
	driver := openEmojiPanel(t, m)
	joined := labelValues(driver.Snapshot())
	found := false
	for _, v := range joined {
		if v == i18n.T("emoji_favorites_empty") {
			found = true
		}
	}
	if !found {
		t.Fatalf("empty-favorites state missing: %v", joined)
	}
}
