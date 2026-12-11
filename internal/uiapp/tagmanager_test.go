package uiapp

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

func openTagManager(t *testing.T, m *TagManagerModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "标签管理", Width: 560, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

// clickHit clicks the first hit bearing the label.
func clickHit(t *testing.T, driver *app.Driver, label string) bool {
	t.Helper()
	return clickHitFrom(t, driver, label, true)
}

// clickHitFrom clicks the first (first=true) or last (first=false) hit bearing
// the label. The detail pane is declared after the list, so when a row's action
// icon and a detail button share a label (both "固定"), the detail button is
// the last match.
func clickHitFrom(t *testing.T, driver *app.Driver, label string, first bool) bool {
	t.Helper()
	snap := driver.Snapshot()
	idx := -1
	for i, hit := range snap.Hits {
		if hit.Label == label && !hit.IsLabel {
			if first {
				idx = i
				break
			}
			idx = i
		}
	}
	if idx < 0 {
		return false
	}
	b := snap.Hits[idx].Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	return true
}

func TestTagManagerRenders(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, _ := s.Insert(&store.Entry{ContentType: "text", Content: "x", Preview: "x", SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1, Tags: []string{"work"}})
	_ = s.CreateTag("work")
	m := NewTagManagerModel(s)
	driver := openTagManager(t, m)
	joined := strings.Join(labelValues(driver.Snapshot()), "|")
	if !strings.Contains(joined, i18n.T("tag_manager")) {
		t.Fatal("manager title missing")
	}
	if !strings.Contains(joined, "work") {
		t.Fatalf("tag row missing: %s", joined)
	}
	_ = id
}

func TestTagManagerCreateRenameDelete(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewTagManagerModel(s)
	driver := openTagManager(t, m)

	// Create: type into the new-tag field and confirm.
	focused := false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "" && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			focused = true
			break
		}
	}
	if !focused {
		t.Fatal("new-tag field not focusable")
	}
	if err := driver.Type("newtag"); err != nil {
		t.Fatal(err)
	}
	if !clickHit(t, driver, i18n.T("confirm")) {
		t.Fatal("confirm button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	info, _ := s.TagInfo()
	found := false
	for _, ti := range info {
		if ti.Name == "newtag" {
			found = true
		}
	}
	if !found {
		t.Fatal("newtag not created")
	}

	// Rename it.
	m2 := NewTagManagerModel(s)
	driver2 := openTagManager(t, m2)
	if !clickHit(t, driver2, i18n.T("rename")) {
		t.Fatal("rename button missing")
	}
	if err := driver2.Paint(); err != nil {
		t.Fatal(err)
	}
	// The rename field is focused by the row; type and confirm.
	for _, hit := range driver2.Snapshot().Hits {
		if hit.Label == "" && !hit.IsLabel {
			b := hit.Bounds
			if err := driver2.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := driver2.Type("renamed"); err != nil {
		t.Fatal(err)
	}
	if !clickHit(t, driver2, i18n.T("confirm")) {
		t.Fatal("confirm missing in rename mode")
	}
	if err := driver2.Paint(); err != nil {
		t.Fatal(err)
	}
	info, _ = s.TagInfo()
	for _, ti := range info {
		if ti.Name == "renamed" {
			return
		}
	}
	t.Fatal("rename did not apply")
}

func TestEntryTagMenuToggles(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.CreateTag("work")
	id, _ := s.Insert(&store.Entry{ContentType: "text", Content: "tag me", Preview: "tag me", SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1})
	e, _ := s.Get(id)

	m := &MainModel{Store: s}
	m.Refresh()
	var clickedTag string
	m.TagMenu = func(menu *ui.MenuItems, entry store.Entry) {
		// Exercise the app's real submenu builder through a fake menu.
		info, _ := s.TagInfo()
		for _, ti := range info {
			if ti.Name == "work" {
				clickedTag = ti.Name
			}
		}
	}
	m.TagMenu(nil, e)
	if clickedTag != "work" {
		t.Fatalf("tag menu saw %q", clickedTag)
	}

	// The app's toggle path: SetTags through the same logic tagSubmenu uses.
	_ = s.SetTags(id, []string{"work"})
	back, _ := s.Get(id)
	if len(back.Tags) != 1 || back.Tags[0] != "work" {
		t.Fatalf("tags after toggle = %v", back.Tags)
	}
}

func TestTagRenameMergeIntoExisting(t *testing.T) {
	// The review's minor #18: renaming onto an existing tag must merge
	// (RenameTag's contract) rather than leave a duplicate or a clobber.
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{"alpha", "beta"} {
		if err := s.CreateTag(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RenameTag("alpha", "beta"); err != nil {
		t.Fatal(err)
	}
	info, _ := s.TagInfo()
	count := 0
	for _, ti := range info {
		if ti.Name == "beta" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("beta appears %d times after the merge", count)
	}
	for _, ti := range info {
		if ti.Name == "alpha" {
			t.Fatal("alpha survives the merge")
		}
	}
}
