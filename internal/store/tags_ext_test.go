package store

import "testing"

func seedTagged(t *testing.T, s *Store, content string, tags ...string) int64 {
	t.Helper()
	id, err := s.Insert(&Entry{
		ContentType: "text", Content: content, SourceApp: "test",
		Timestamp: 1000, CreatedAt: 1000, SortAt: 1000, Preview: content, Tags: tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateTagIdempotent(t *testing.T) {
	s := openMem(t)
	if err := s.CreateTag("work"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTag("work"); err != nil {
		t.Fatalf("second create: %v", err)
	}
	info, err := s.TagInfo()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ti := range info {
		if ti.Name == "work" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("tag 'work' rows = %d, want 1", count)
	}
}

func TestRenameTagSyncsEntries(t *testing.T) {
	s := openMem(t)
	seedTagged(t, s, "a", "old")
	seedTagged(t, s, "b", "old", "keep")
	if err := s.CreateTag("old"); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameTag("old", "new"); err != nil {
		t.Fatal(err)
	}
	// entry_tags rows moved.
	entries, err := s.GetEntriesByTag("new")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries by 'new' = %d, want 2", len(entries))
	}
	if old, _ := s.GetEntriesByTag("old"); len(old) != 0 {
		t.Fatalf("entries by 'old' = %d, want 0", len(old))
	}
	// saved_tags renamed.
	info, _ := s.TagInfo()
	names := map[string]bool{}
	for _, ti := range info {
		names[ti.Name] = true
	}
	if !names["new"] || names["old"] {
		t.Fatalf("saved_tags after rename: %v", names)
	}
}

func TestDeleteTagFromAllCounts(t *testing.T) {
	s := openMem(t)
	seedTagged(t, s, "a", "gone")
	seedTagged(t, s, "b", "gone", "stay")
	seedTagged(t, s, "c") // no tags
	n, err := s.DeleteTagFromAll("gone")
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("affected entries = %d, want 2", n)
	}
	if entries, _ := s.GetEntriesByTag("gone"); len(entries) != 0 {
		t.Fatalf("entries by 'gone' = %d", len(entries))
	}
	// The other tag survives.
	if entries, _ := s.GetEntriesByTag("stay"); len(entries) != 1 {
		t.Fatalf("entries by 'stay' = %d, want 1", len(entries))
	}
}

func TestGetEntriesByTag(t *testing.T) {
	s := openMem(t)
	seedTagged(t, s, "first", "x")
	seedTagged(t, s, "second", "x", "y")
	entries, err := s.GetEntriesByTag("x")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
}

func TestTagColorsRoundTrip(t *testing.T) {
	s := openMem(t)
	if err := s.SetTagColor("work", "#4CAF50"); err != nil {
		t.Fatal(err)
	}
	colors, err := s.TagColors()
	if err != nil {
		t.Fatal(err)
	}
	if colors["work"] != "#4CAF50" {
		t.Fatalf("colors = %v", colors)
	}
}

func TestRenameTagMergesIntoExisting(t *testing.T) {
	s := openMem(t)
	// An entry carries BOTH the old and the new tag: the blind UPDATE would
	// collide on the (entry_id, tag) primary key and roll the whole rename
	// back (the review's important #6).
	id, err := s.Insert(&Entry{
		ContentType: "text", Content: "both", Preview: "both",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
		Tags: []string{"old", "new"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTag("old"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTag("new"); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameTag("old", "new"); err != nil {
		t.Fatalf("rename into an existing tag: %v", err)
	}
	back, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Tags) != 1 || back.Tags[0] != "new" {
		t.Fatalf("tags after merge = %v, want [new]", back.Tags)
	}
	// The old tag is gone from saved_tags too.
	info, _ := s.TagInfo()
	for _, ti := range info {
		if ti.Name == "old" {
			t.Fatal("the old tag survived the merge")
		}
	}
}

func TestDeleteTagFromAllRefreshesTagsColumn(t *testing.T) {
	s := openMem(t)
	id, err := s.Insert(&Entry{
		ContentType: "text", Content: "tagged", Preview: "tagged",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
		Tags: []string{"gone"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTag("gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTagFromAll("gone"); err != nil {
		t.Fatal(err)
	}
	// The denormalised column must be [] now (the review's minor #14: the
	// refresh ran after the delete and missed the row).
	var tags string
	if err := s.DB().QueryRow(`SELECT tags FROM clipboard_history WHERE id=?`, id).Scan(&tags); err != nil {
		t.Fatal(err)
	}
	if tags != "[]" {
		t.Fatalf("tags column = %q, want []", tags)
	}
	// And a reader through Get agrees.
	back, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Tags) != 0 {
		t.Fatalf("tags = %v, want none", back.Tags)
	}
}
