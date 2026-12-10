package store

import (
	"testing"
	"time"
)

func seedEntry(t *testing.T, s *Store, e Entry) Entry {
	t.Helper()
	id, err := s.Insert(&e)
	if err != nil {
		t.Fatal(err)
	}
	e.ID = id
	return e
}

func textEntry(content, preview string, ts int64) Entry {
	return Entry{
		ContentType: "text", Content: content, SourceApp: "test",
		Timestamp: ts, CreatedAt: ts, SortAt: ts, Preview: preview,
	}
}

func TestInsertGetRoundTrip(t *testing.T) {
	s := openMem(t)
	now := time.Now().UnixMilli()
	e := textEntry("hello 世界", "hello 世界", now)
	e.HTMLContent = strPtr("<b>hello</b>")
	e.SourceAppPath = strPtr(`C:\apps\notepad.exe`)
	e.IsPinned = true
	e.PinnedOrder = 7
	e.Note = "memo"
	e.Tags = []string{"work", "重要"}
	got := seedEntry(t, s, e)
	if got.ID == 0 {
		t.Fatal("Insert returned id 0")
	}
	back, err := s.Get(got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Content != e.Content || back.Preview != e.Preview || back.ContentType != e.ContentType {
		t.Fatalf("round trip mismatch: %+v", back)
	}
	if back.HTMLContent == nil || *back.HTMLContent != "<b>hello</b>" {
		t.Fatalf("html lost: %+v", back.HTMLContent)
	}
	if back.SourceAppPath == nil || *back.SourceAppPath != `C:\apps\notepad.exe` {
		t.Fatalf("source path lost: %+v", back.SourceAppPath)
	}
	if !back.IsPinned || back.PinnedOrder != 7 {
		t.Fatalf("pin lost: %+v", back)
	}
	if back.Note != "memo" {
		t.Fatalf("note lost: %q", back.Note)
	}
	if len(back.Tags) != 2 || back.Tags[0] != "work" || back.Tags[1] != "重要" {
		t.Fatalf("tags lost: %v", back.Tags)
	}
}

func TestListOrderPinnedFirst(t *testing.T) {
	s := openMem(t)
	base := time.Now().UnixMilli()
	a := seedEntry(t, s, textEntry("a", "a", base))      // newest unpinned
	b := seedEntry(t, s, textEntry("b", "b", base-1000)) // older unpinned
	p := seedEntry(t, s, textEntry("p", "p", base-2000)) // oldest but pinned
	s.SetPinned(p.ID, true, 5)
	// b used later: bump its sort_at above a's? No — keep a newest to test pinned beats recency.
	rows, total, err := s.List(ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if rows[0].ID != p.ID {
		t.Fatalf("pinned entry not first: got %d (p=%d a=%d b=%d)", rows[0].ID, p.ID, a.ID, b.ID)
	}
	if rows[1].ID != a.ID || rows[2].ID != b.ID {
		t.Fatalf("unpinned order wrong: %d %d want %d %d", rows[1].ID, rows[2].ID, a.ID, b.ID)
	}
}

func TestListFilterByType(t *testing.T) {
	s := openMem(t)
	base := time.Now().UnixMilli()
	seedEntry(t, s, textEntry("txt", "txt", base))
	img := textEntry("C:\\pic.png", "[Image Content]", base-10)
	img.ContentType = "image"
	img.IsExternal = true
	seedEntry(t, s, img)
	rows, total, err := s.List(ListFilter{ContentType: "image", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ContentType != "image" {
		t.Fatalf("type filter wrong: total=%d rows=%+v", total, rows)
	}
}

func TestListSearch(t *testing.T) {
	s := openMem(t)
	base := time.Now().UnixMilli()
	seedEntry(t, s, textEntry("meeting notes tomorrow", "meeting notes tomorrow", base))
	seedEntry(t, s, textEntry("groceries", "groceries", base-10))
	rows, total, err := s.List(ListFilter{Query: "meeting", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || rows[0].Preview != "meeting notes tomorrow" {
		t.Fatalf("search wrong: total=%d rows=%+v", total, rows)
	}
}

func TestListPagination(t *testing.T) {
	s := openMem(t)
	base := time.Now().UnixMilli()
	for i := 0; i < 150; i++ {
		seedEntry(t, s, textEntry("x", "item", base-int64(i)))
	}
	page1, total, err := s.List(ListFilter{Offset: 0, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if total != 150 || len(page1) != 100 {
		t.Fatalf("page1: total=%d len=%d", total, len(page1))
	}
	page2, _, err := s.List(ListFilter{Offset: 100, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2) != 50 {
		t.Fatalf("page2 len = %d, want 50", len(page2))
	}
	seen := map[int64]bool{}
	for _, e := range append(page1, page2...) {
		if seen[e.ID] {
			t.Fatalf("duplicate id %d across pages", e.ID)
		}
		seen[e.ID] = true
	}
}

func TestBumpUseUpdatesSortAtAndCount(t *testing.T) {
	s := openMem(t)
	base := time.Now().UnixMilli()
	e := seedEntry(t, s, textEntry("bump me", "bump me", base-5000))
	if err := s.BumpUse(e.ID, base); err != nil {
		t.Fatal(err)
	}
	back, err := s.Get(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.UseCount != 1 {
		t.Fatalf("use_count = %d, want 1", back.UseCount)
	}
	if back.LastUsedAt != base || back.SortAt != base {
		t.Fatalf("last_used_at=%d sort_at=%d, want %d", back.LastUsedAt, back.SortAt, base)
	}
}

func TestSetTagsRoundTrip(t *testing.T) {
	s := openMem(t)
	e := seedEntry(t, s, textEntry("tagged", "tagged", time.Now().UnixMilli()))
	if err := s.SetTags(e.ID, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	back, err := s.Get(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Tags) != 2 || back.Tags[0] != "a" || back.Tags[1] != "b" {
		t.Fatalf("tags = %v", back.Tags)
	}
	// Replace, not append.
	if err := s.SetTags(e.ID, []string{"c"}); err != nil {
		t.Fatal(err)
	}
	back, _ = s.Get(e.ID)
	if len(back.Tags) != 1 || back.Tags[0] != "c" {
		t.Fatalf("tags after replace = %v", back.Tags)
	}
	// Empty clears.
	if err := s.SetTags(e.ID, nil); err != nil {
		t.Fatal(err)
	}
	back, _ = s.Get(e.ID)
	if len(back.Tags) != 0 {
		t.Fatalf("tags after clear = %v", back.Tags)
	}
}

func TestSetNoteAndUpdate(t *testing.T) {
	s := openMem(t)
	e := seedEntry(t, s, textEntry("noted", "noted", time.Now().UnixMilli()))
	if err := s.SetNote(e.ID, "hello note"); err != nil {
		t.Fatal(err)
	}
	back, _ := s.Get(e.ID)
	if back.Note != "hello note" {
		t.Fatalf("note = %q", back.Note)
	}
	e.Note = "updated"
	e.Preview = "updated preview"
	if err := s.Update(&e); err != nil {
		t.Fatal(err)
	}
	back, _ = s.Get(e.ID)
	if back.Note != "updated" || back.Preview != "updated preview" {
		t.Fatalf("update lost: %+v", back)
	}
}

func TestDeleteRemoves(t *testing.T) {
	s := openMem(t)
	e := seedEntry(t, s, textEntry("gone", "gone", time.Now().UnixMilli()))
	if err := s.Delete(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(e.ID); err == nil {
		t.Fatal("Get after Delete succeeded")
	}
	_, total, err := s.List(ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Fatalf("total after delete = %d", total)
	}
}

func strPtr(s string) *string { return &s }
