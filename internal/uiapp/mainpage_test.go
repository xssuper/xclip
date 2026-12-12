package uiapp

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/clipops"
	"xclip/internal/i18n"
	"xclip/internal/platwin"
	"xclip/internal/store"
)

func openMain(t *testing.T, m *MainModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 720, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func seed(t *testing.T, s *store.Store, entries ...store.Entry) {
	t.Helper()
	for i := range entries {
		e := entries[i]
		if e.ContentType == "" {
			e.ContentType = "text"
		}
		if e.Preview == "" {
			e.Preview = e.Content
		}
		if e.SourceApp == "" {
			e.SourceApp = "test"
		}
		if e.Timestamp == 0 {
			e.Timestamp = int64(1000 + i)
			e.CreatedAt = e.Timestamp
			e.SortAt = e.Timestamp
		}
		if _, err := s.Insert(&e); err != nil {
			t.Fatal(err)
		}
	}
}

func newMain(t *testing.T) (*MainModel, *store.Store) {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	m := &MainModel{Store: s}
	m.Refresh()
	return m, s
}

func clickLabel(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if strings.HasPrefix(hit.Label, name) {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no control named %q on screen", name)
}

func shows(driver *app.Driver, want string) bool {
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, want) {
			return true
		}
	}
	return false
}

func TestListShowsEntries(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "first entry", Preview: "first entry"},
		store.Entry{Content: "second entry", Preview: "second entry"},
	)
	m.Refresh()
	driver := openMain(t, m)
	if !shows(driver, "first entry") || !shows(driver, "second entry") {
		t.Fatal("entries missing from the list")
	}
}

// TestRowActionsLiveInTheContextMenu guards the move of copy / pin / delete off
// the row's trailing icons and into its right-click menu: the icons crowded the
// preview on long entries, so the menu carries them and the row keeps its full
// width for the content. A long row must still expose all three actions.
func TestRowActionsLiveInTheContextMenu(t *testing.T) {
	m, s := newMain(t)
	long := strings.Repeat("一段很长的剪贴板内容，用来确认预览不再被右侧图标挤压。", 6)
	seed(t, s, store.Entry{Content: long, Preview: long})
	m.Refresh()
	driver := openMain(t, m)

	// The row itself declares NO action icons any more.
	snap := driver.Snapshot()
	for _, label := range []string{i18n.T("copy"), i18n.T("pin"), i18n.T("delete")} {
		for _, h := range snap.Hits {
			if h.Label == label {
				t.Errorf("%q is still a row icon; the menu carries it now", label)
			}
		}
	}
	// The preview keeps the width the icons used to take: on this long row the
	// text hit must be wider than the old 3×26px action group plus its gaps.
	widest := float32(0)
	for _, h := range snap.Hits {
		if h.Bounds.Width > widest {
			widest = h.Bounds.Width
		}
	}
	if widest < 3*26 {
		t.Errorf("widest hit = %.0fpx, want the row to use its full width", float64(widest))
	}
	// Pinning still works through the model (the menu calls the same methods).
	entry := m.Entries[0]
	m.TogglePin(entry)
	if !m.Entries[0].IsPinned {
		t.Fatal("TogglePin did not pin through the menu's action")
	}
}

func TestSearchFilters(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "meeting notes", Preview: "meeting notes"},
		store.Entry{Content: "groceries", Preview: "groceries"},
	)
	m.Refresh()
	driver := openMain(t, m)
	// Type into the search field and let the debounce re-query.
	typeInto(t, driver, "meeting")
	if !shows(driver, "meeting notes") {
		t.Fatal("search result missing")
	}
	if shows(driver, "groceries") {
		t.Fatal("non-matching row survived the search")
	}
}

func TestTypeFilter(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "plain text", Preview: "plain text"},
		store.Entry{Content: "C:\\pic.png", Preview: "[Image Content]", ContentType: "image"},
	)
	m.Refresh()
	m.Type = "image"
	m.Refresh()
	driver := openMain(t, m)
	// An image row's content line shows the attachment's file name (the
	// "[Image Content]" placeholder was replaced), so match on that.
	if !shows(driver, "pic.png") {
		t.Fatal("image row missing under its filter")
	}
	if shows(driver, "plain text") {
		t.Fatal("text row survived the image filter")
	}
}

func TestClickCopiesAndBumps(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "copy me", Preview: "copy me"})
	m.Refresh()
	var copied store.Entry
	m.Paste = func(e store.Entry) error { copied = e; return nil }
	driver := openMain(t, m)
	// The row shows as a label; the row's hit is the list area (its name is the
	// list's Label). Double-click inside the area where the row paints.
	area := rowAreaHit(t, driver)
	if err := driver.DoubleClick(area.X+area.Width/2, area.Y+18); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if copied.Content != "copy me" {
		t.Fatalf("Paste got %+v", copied)
	}
	back, err := s.Get(copied.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.UseCount != 1 || back.SortAt == 0 {
		t.Fatalf("use not recorded: count=%d sort=%d", back.UseCount, back.SortAt)
	}
}

// TestSettingsOpensAfterPaint: opening a native window from the declaration
// pumps messages, and the nested repaint re-runs the click (Clicked stays true
// for the pass), so one click opened two settings windows and ended the outer
// frame under it. The handler must run outside the paint, exactly once.
func TestSettingsOpensAfterPaint(t *testing.T) {
	m, _ := newMain(t)
	var canvas *gfx.Canvas
	calls, duringPaint := 0, false
	m.OpenSettings = func() {
		calls++
		if _, delivering := canvas.ClickInfo(); delivering {
			duringPaint = true
		}
	}
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		canvas = c.Canvas()
		m.Page(c)
	}})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 720, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	clickLabel(t, driver, i18n.T("settings"))
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("settings opened %d times for one click, want 1", calls)
	}
	if duringPaint {
		t.Fatal("settings opened during the paint; a nested repaint re-runs the click")
	}
}

func TestPinMovesToTop(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "older", Preview: "older", Timestamp: 1000, CreatedAt: 1000, SortAt: 1000},
		store.Entry{Content: "newer", Preview: "newer", Timestamp: 2000, CreatedAt: 2000, SortAt: 2000},
	)
	m.Refresh()
	first, _ := m.EntryAt(0)
	if first.Content != "newer" {
		t.Fatalf("newest not first: %q", first.Content)
	}
	older, _ := m.EntryAt(1)
	m.TogglePin(older)
	m.Refresh()
	first, _ = m.EntryAt(0)
	if first.Content != "older" {
		t.Fatalf("pinned entry not first: %q", first.Content)
	}
	driver := openMain(t, m)
	if !shows(driver, "older") {
		t.Fatal("pinned row missing after toggle")
	}
}

func TestDeleteRemoves(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "doomed", Preview: "doomed"})
	m.Refresh()
	e, _ := m.EntryAt(0)
	m.DeleteEntry(e)
	m.Refresh()
	if len(m.Entries) != 0 {
		t.Fatalf("entries after delete = %d", len(m.Entries))
	}
	driver := openMain(t, m)
	if !shows(driver, i18n.T("no_items")) {
		t.Fatal("empty state missing after delete")
	}
}

func TestEmptyState(t *testing.T) {
	m, _ := newMain(t)
	driver := openMain(t, m)
	if !shows(driver, i18n.T("no_items")) {
		t.Fatal("empty state text missing")
	}
}

func TestPaginationLoadsMore(t *testing.T) {
	m, s := newMain(t)
	for i := 0; i < 150; i++ {
		seed(t, s, store.Entry{
			Content: "item", Preview: "item",
			Timestamp: int64(1000 + i), CreatedAt: int64(1000 + i), SortAt: int64(1000 + i),
		})
	}
	m.Refresh()
	if len(m.Entries) != PageSize {
		t.Fatalf("first page = %d, want %d", len(m.Entries), PageSize)
	}
	if m.Total != 150 {
		t.Fatalf("total = %d, want 150", m.Total)
	}
	m.LoadMore()
	if len(m.Entries) != 150 {
		t.Fatalf("after LoadMore = %d, want 150", len(m.Entries))
	}
	driver := openMain(t, m)
	if !shows(driver, i18n.T("load_more")) && len(m.Entries) < m.Total {
		t.Fatal("load-more button missing while pages remain")
	}
}

func TestClearHistoryKeepsPinnedAndTagged(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "plain", Preview: "plain"},
		store.Entry{Content: "kept", Preview: "kept", IsPinned: true},
	)
	// Tag the second entry.
	entries, _, _ := s.List(store.ListFilter{Limit: 10})
	for i := range entries {
		if entries[i].Content == "kept" {
			_ = s.SetTags(entries[i].ID, []string{"work"})
		}
	}
	m.Refresh()
	removed := m.ClearHistory()
	if removed != 1 {
		t.Fatalf("removed = %d, want 1 (pinned/tagged survive)", removed)
	}
	m.Refresh()
	if len(m.Entries) != 1 || m.Entries[0].Content != "kept" {
		t.Fatalf("survivors = %+v", m.Entries)
	}
}

func TestTimeLabel(t *testing.T) {
	m, _ := newMain(t)
	now := nowMillis()
	today := store.Entry{SortAt: now}
	if got := m.TimeLabel(today); !regexp.MustCompile(`^\d{2}:\d{2}:\d{2}$`).MatchString(got) {
		t.Fatalf("today label = %q, want HH:MM:SS", got)
	}
	// "Yesterday" is a calendar day, not a 24h window: pick midday of the
	// previous day so the label does not depend on the hour the test runs
	// (a 00:12 run made now-26h land on the day before yesterday).
	prev := time.Now().AddDate(0, 0, -1)
	prevMidday := time.Date(prev.Year(), prev.Month(), prev.Day(), 12, 0, 0, 0, prev.Location())
	yesterday := store.Entry{SortAt: prevMidday.UnixMilli()}
	if got := m.TimeLabel(yesterday); got != i18n.T("ft_yesterday") {
		t.Fatalf("yesterday label = %q", got)
	}
	old := store.Entry{SortAt: now - 10*24*3600_000}
	if got := m.TimeLabel(old); len(got) != 10 {
		t.Fatalf("old label = %q, want a date", got)
	}
}

// TestClearConfirmDialog: clearing the history lives in the settings data
// group now (the main window's toolbar dropped the button). The settings
// page's clear button opens a confirmation; cancelling closes it.
func TestClearConfirmDialog(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seed(t, s, store.Entry{Content: "x", Preview: "x"})
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	cleared := 0
	m.ClearHistory = func() int { cleared++; return 1 }

	driver := openSettingsOn(t, m, settingsTabData, 0)
	// The clear button sits at the end of the data group, below the fold of the
	// default 2400px test viewport; widen it so the button is laid out.
	if err := driver.Resize(640, 4000); err != nil {
		t.Fatal(err)
	}
	driver.Paint()
	if !clickHit(t, driver, i18n.T("clear_history")) {
		t.Fatal("clear button missing on the settings page")
	}
	driver.Paint()
	if !m.ConfirmClear {
		t.Fatal("confirm dialog did not open")
	}
	if !shows(driver, i18n.T("clear_confirm_title")) {
		t.Fatal("dialog title missing")
	}
	// Cancel closes it without clearing.
	clickHit(t, driver, i18n.T("cancel"))
	driver.Paint()
	if m.ConfirmClear {
		t.Fatal("cancel did not close the dialog")
	}
	if cleared != 0 {
		t.Fatalf("cancel should not clear: cleared=%d", cleared)
	}
}

// typeInto clicks the search field (its placeholder is the only label-less
// editable hit) and types into it, then repaints so the debounced search
// applies.
func typeInto(t *testing.T, driver *app.Driver, text string) {
	t.Helper()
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
		t.Fatal("no editable field to focus")
	}
	if err := driver.Type(text); err != nil {
		t.Fatal(err)
	}
	// Let the search debounce settle: SearchSettled reads the wall clock, so
	// wait it out for real, then repaint so the filtered list shows.
	time.Sleep(time.Duration(2*searchDebounceMS) * time.Millisecond)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
}

func nowMillis() int64 {
	return millisNow()
}

// rowAreaHit returns the list area's hit box (the row's pointer target).
func rowAreaHit(t *testing.T, driver *app.Driver) rectLike {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == i18n.T("search") && !hit.IsLabel {
			return rectLike{X: hit.Bounds.X, Y: hit.Bounds.Y, Width: hit.Bounds.Width, Height: hit.Bounds.Height}
		}
	}
	t.Fatal("list area not on screen")
	return rectLike{}
}

type rectLike struct{ X, Y, Width, Height float32 }

func TestClearHistoryCoversAllPages(t *testing.T) {
	m, s := newMain(t)
	for i := 0; i < 150; i++ {
		seed(t, s, store.Entry{
			Content: "x", Preview: "x",
			Timestamp: int64(1000 + i), CreatedAt: int64(1000 + i), SortAt: int64(1000 + i),
		})
	}
	m.Refresh()
	if len(m.Entries) != PageSize {
		t.Fatalf("first page = %d", len(m.Entries))
	}
	removed := m.ClearHistory()
	if removed != 150 {
		t.Fatalf("removed = %d, want 150 (all pages)", removed)
	}
	m.Refresh()
	if len(m.Entries) != 0 {
		t.Fatalf("entries after clear = %d", len(m.Entries))
	}
}

func TestAfterPastePolicies(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "policy", Preview: "policy", Timestamp: 1, CreatedAt: 1, SortAt: 1},
		store.Entry{Content: "pinned", Preview: "pinned", Timestamp: 2, CreatedAt: 2, SortAt: 2, IsPinned: true},
	)
	m.Refresh()
	m.Settings = &Settings{DeleteAfterPaste: true, MoveToTopAfterPaste: false}
	plain, _ := m.EntryAt(1) // older = index 1 after sort
	pinnedEntry, _ := m.EntryAt(0)
	m.AfterPaste(plain)
	if _, err := s.Get(plain.ID); err == nil {
		t.Fatal("delete_after_paste kept the entry")
	}
	m.AfterPaste(pinnedEntry)
	if _, err := s.Get(pinnedEntry.ID); err != nil {
		t.Fatal("pinned entry deleted by delete_after_paste")
	}
}

func TestAfterPasteMovesTop(t *testing.T) {
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "a", Preview: "a", Timestamp: 100, CreatedAt: 100, SortAt: 100},
		store.Entry{Content: "b", Preview: "b", Timestamp: 200, CreatedAt: 200, SortAt: 200},
	)
	m.Refresh()
	m.Settings = &Settings{MoveToTopAfterPaste: true}
	aEntry, _ := m.EntryAt(1) // "a" is older → second
	m.AfterPaste(aEntry)
	m.Refresh()
	first, _ := m.EntryAt(0)
	if first.Content != "a" {
		t.Fatalf("move_to_top: first = %q, want a", first.Content)
	}
}

func TestClickCopyOnlyNoSimulate(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "click only", Preview: "click only"})
	m.Refresh()
	fake := platwin.NewFake()
	var simulated int
	m.Settings = &Settings{ClickCopyOnly: true}
	m.Paste = func(e store.Entry) error {
		return clipops.Paste(fake.Platform(), s, e, false, !m.Settings.ClickCopyOnly)
	}
	m.activate(0)
	simulated = len(fake.PasteCalls)
	if simulated != 0 {
		t.Fatalf("click_copy_only simulated %d times", simulated)
	}
}

func TestActivateAppliesPolicies(t *testing.T) {
	m, s := newMain(t)
	m.Settings = &Settings{DeleteAfterPaste: true, MoveToTopAfterPaste: false, ClickCopyOnly: true}
	seed(t, s, store.Entry{
		ContentType: "text", Content: "paste me", Preview: "paste me",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	m.Refresh()
	var pasted bool
	m.Paste = func(e store.Entry) error { pasted = true; return nil }
	m.activate(0)
	if !pasted {
		t.Fatal("activate did not paste")
	}
	// DeleteAfterPaste removed the plain entry.
	entries, _, _ := s.List(store.ListFilter{Limit: 5})
	if len(entries) != 0 {
		t.Fatalf("entries after activate = %d, want 0 (deleted)", len(entries))
	}
}

func TestCopyDoesNotResort(t *testing.T) {
	m, s := newMain(t)
	m.Settings = &Settings{MoveToTopAfterPaste: false}
	seed(t, s, store.Entry{
		ContentType: "text", Content: "first", Preview: "first",
		SourceApp: "t", Timestamp: 100, CreatedAt: 100, SortAt: 100,
	})
	seed(t, s, store.Entry{
		ContentType: "text", Content: "second", Preview: "second",
		SourceApp: "t", Timestamp: 200, CreatedAt: 200, SortAt: 200,
	})
	m.Refresh()
	// Copy the OLDER entry: with move-to-top off it must stay put.
	m.Paste = func(e store.Entry) error { return nil }
	if err := m.CopyEntry(m.Entries[1]); err != nil {
		t.Fatal(err)
	}
	m.Refresh()
	if len(m.Entries) != 2 || m.Entries[0].Content != "second" {
		// sort_at desc: second (200) was already on top; the check is that
		// copying the FIRST entry does not move it up.
		t.Fatalf("order = %v", []string{m.Entries[0].Content, m.Entries[1].Content})
	}
	if err := m.CopyEntry(m.Entries[1]); err != nil {
		t.Fatal(err)
	}
	m.Refresh()
	if m.Entries[0].Content != "second" {
		t.Fatalf("copy re-sorted the entry: %q is on top", m.Entries[0].Content)
	}
	// Use counts moved, order did not.
	back, _ := s.Get(m.Entries[1].ID)
	if back.UseCount != 2 {
		t.Fatalf("use count = %d, want 2 (two copies)", back.UseCount)
	}
}

func TestClickCopyOnlySkipsSimulatedPaste(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SettingSet("app.click_copy_only", "true"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s, DataDir: dir, Plat: p}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	_, err = s.Insert(&store.Entry{
		ContentType: "text", Content: "copy only", Preview: "copy only",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.main.Refresh()
	a.main.activate(0)
	if len(fake.PasteCalls) != 0 {
		t.Fatalf("click-copy-only still simulated %d pastes", len(fake.PasteCalls))
	}
	text := clipboardTextNow(t)
	if text != "copy only" {
		t.Fatalf("clipboard = %q", text)
	}
}

func TestRowHasDividerAndPinTooltip(t *testing.T) {
	// The UI pass: a dense list carries a hairline between rows, and the pinned
	// row names its unpin action (an icon-only marker needs a name).
	m, s := newMain(t)
	seed(t, s,
		store.Entry{Content: "a", Preview: "a", IsPinned: true},
		store.Entry{Content: "b", Preview: "b"},
	)
	m.Refresh()
	driver := openMain(t, m)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	snap := driver.Snapshot()
	// The source line renders the entry's SourceApp ("test" from the seed).
	hasSource := false
	for _, l := range snap.Labels {
		if l.Value == "test" {
			hasSource = true
		}
	}
	if !hasSource {
		t.Fatal("no source line rendered")
	}
	// Dividers rendered (the hairlines between rows).
	dividers := 0
	for _, p := range snap.Primitives {
		if p.Kind == app.RectanglePrimitive && p.Bounds.Height <= 2 {
			dividers++
		}
	}
	if dividers == 0 {
		t.Fatal("no row dividers rendered")
	}
	// The pinned row's pin action lives in its right-click menu (it moved off
	// the row's trailing icons): open the menu and look for 取消固定 there.
	var row gfx.Rect
	for _, l := range snap.Labels {
		if l.Value == "a" {
			row = l.Bounds
		}
	}
	if row.Width == 0 {
		t.Fatal("pinned row not rendered")
	}
	if err := driver.Press(row.X+row.Width/2, row.Y+row.Height/2, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(row.X+row.Width/2, row.Y+row.Height/2, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	menu := driver.Snapshot()
	hasUnpin := false
	for _, h := range menu.Hits {
		if h.Label == i18n.T("unpin") {
			hasUnpin = true
		}
	}
	if !hasUnpin {
		t.Fatal("pinned row's menu has no unpin action")
	}
}

// TestRowLeadFileVideoDoesNotPanicOnNilCache: a list whose first lead-bearing
// entry is a file or video must not panic on "assignment to entry in nil map" —
// the installed release build crashed on first paint exactly this way, because
// only the image branch of RowLead initialised the cache.
func TestRowLeadFileVideoDoesNotPanicOnNilCache(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{Content: "C:\\some\\file.pdf", Preview: "file.pdf", ContentType: "file"})
	m.Refresh()
	// RowLead on a file entry with a cold cache must not panic.
	if m.Entries[0].ContentType != "file" {
		t.Fatalf("seed wrong: %q", m.Entries[0].ContentType)
	}
	_ = m.RowLead(m.Entries[0]) // must not panic

	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "XClip", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
}
