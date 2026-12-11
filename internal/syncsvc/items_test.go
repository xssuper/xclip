package syncsvc

import (
	"os"
	"path/filepath"
	"testing"

	"xclip/internal/store"
)

func seedEntry(t *testing.T, s *store.Store, e *store.Entry) store.Entry {
	t.Helper()
	id, err := s.Insert(e)
	if err != nil {
		t.Fatal(err)
	}
	e.ID = id
	back, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

func textEntry(content string) *store.Entry {
	return &store.Entry{
		ContentType: "text", Content: content, Preview: content,
		SourceApp: "notepad.exe", Timestamp: 1000, CreatedAt: 1000, SortAt: 1000,
	}
}

func TestEntriesToItemsFilters(t *testing.T) {
	s := openMem(t)
	entries := []store.Entry{
		*textEntry("plain"),
		{ContentType: "image", Content: "/tmp/gone.png", Preview: "[Image Content]", Timestamp: 1, CreatedAt: 1, SortAt: 1},
		{ContentType: "text", Content: "secret", Preview: "secret", SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1, Tags: []string{"sensitive"}},
		{ContentType: "video", Content: "/tmp/a.mp4", Preview: "a.mp4", Timestamp: 1, CreatedAt: 1, SortAt: 1},
		{ContentType: "html_thing", Content: "x", Timestamp: 1}, // not a cloud type
	}
	for i := range entries {
		entries[i] = seedEntry(t, s, &entries[i])
	}
	// Default prefs: text+image+file+emoji all on; the missing image file and
	// the sensitive tag still drop.
	items := EntriesToItems(entries, ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true})
	// The plain text and the video (a path: file/video entries sync as paths,
	// no size check) survive; the image drops (missing file), the sensitive
	// tag drops the second text, html_thing is not a cloud type.
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	byContent := map[string]bool{}
	for _, it := range items {
		byContent[it.Content] = true
	}
	if !byContent["plain"] || !byContent["/tmp/a.mp4"] {
		t.Fatalf("items = %+v", items)
	}
	// Prefs off: text only.
	items = EntriesToItems(entries, ContentPrefs{Text: true})
	if len(items) != 1 || items[0].Content != "plain" {
		t.Fatalf("text-only items = %+v", items)
	}
	// Created_at backfill: a zero created_at becomes the timestamp.
	noTimes := []store.Entry{{ContentType: "text", Content: "c", Preview: "c", SourceApp: "t", Timestamp: 777}}
	noTimes[0] = seedEntry(t, s, &noTimes[0])
	items = EntriesToItems(noTimes, ContentPrefs{Text: true})
	if items[0].CreatedAt != 777 || items[0].SortAt != 777 {
		t.Fatalf("backfill = %+v", items[0])
	}
}

func TestSyncKeyAndDigest(t *testing.T) {
	item := Item{ContentType: "text", Content: "hello", Timestamp: 5, Preview: "hello", SourceApp: "t"}
	key := SyncKeyFor(item)
	if key == "" || key[:5] != "text:" {
		t.Fatalf("key = %q", key)
	}
	same := item
	same.ContentHash = ComputeSyncContentHash("text", "hello")
	if SyncKeyFor(same) != key {
		t.Fatal("key unstable across the hash field")
	}
	// A meta field change flips the digest.
	d1 := SyncDigestFor(item)
	changed := item
	changed.UseCount = 3
	if SyncDigestFor(changed) == d1 {
		t.Fatal("use_count change did not flip the digest")
	}
	// Upstream semantics: empty content still hashes (the FNV offset basis),
	// so it keeps a key; only a zero resolved hash yields none.
	if SyncKeyFor(Item{ContentType: "text", Content: ""}) == "" {
		t.Fatal("empty content lost its key")
	}
	if SyncKeyFor(Item{ContentType: "emoji_sync", Content: "x"}) != "" {
		t.Fatal("emoji_sync (unhashable) produced a key")
	}
}

func TestComputeSyncContentHashFNV(t *testing.T) {
	// The FNV-1a 32-bit fingerprint of "hello" (the Rust constant path).
	got := ComputeSyncContentHash("text", "hello")
	want := int64(uint32(0x4F9F2CAB))
	if got != want {
		t.Fatalf("hash = %d, want %d", got, want)
	}
	// Empty text hashes to the offset basis path; the zero guard never fires
	// for "hello".
	if ComputeSyncContentHash("emoji_sync", "x") != 0 {
		t.Fatal("emoji_sync should hash 0 (not in the hash type list)")
	}
}

func TestCollapseBySyncKey(t *testing.T) {
	items := []Item{
		{ContentType: "text", Content: "a", Timestamp: 1},
		{ContentType: "text", Content: "a", Timestamp: 9},
		{ContentType: "text", Content: "b", Timestamp: 5},
	}
	collapsed := CollapseBySyncKey(items)
	if len(collapsed) != 2 {
		t.Fatalf("collapsed = %d", len(collapsed))
	}
	for _, it := range collapsed {
		if it.Content == "a" && it.Timestamp != 9 {
			t.Fatalf("newest timestamp lost: %+v", it)
		}
	}
}

func TestIncrementalDeltaDetectsChanged(t *testing.T) {
	item := Item{ContentType: "text", Content: "x", Timestamp: 1, Preview: "x", SourceApp: "t"}
	key := SyncKeyFor(item)
	digest := SyncDigestFor(item)
	// Unchanged: no delta.
	deltas, collapsed := CollectLocalIncremental([]Item{item}, map[string]string{key: digest})
	if len(deltas) != 0 || len(collapsed) != 1 {
		t.Fatalf("unchanged deltas = %+v", deltas)
	}
	// Changed content: a delta.
	changed := item
	changed.Content = "y"
	deltas, _ = CollectLocalIncremental([]Item{changed}, map[string]string{key: digest})
	if len(deltas) != 1 {
		t.Fatalf("changed deltas = %+v", deltas)
	}
	// Sorted by timestamp.
	deltas, _ = CollectLocalIncremental([]Item{
		{ContentType: "text", Content: "late", Timestamp: 99, Preview: "l", SourceApp: "t"},
		{ContentType: "text", Content: "early", Timestamp: 1, Preview: "e", SourceApp: "t"},
	}, nil)
	if len(deltas) != 2 || deltas[0].Timestamp != 1 {
		t.Fatalf("deltas not sorted: %+v", deltas)
	}
}

func TestShouldPushSnapshot(t *testing.T) {
	// First push (lastTS 0): yes, always.
	if !ShouldPushSnapshot(0, 1, 120, false) {
		t.Fatal("first cycle did not push")
	}
	// Interval passed: yes.
	if !ShouldPushSnapshot(100_000, 221_000, 120, false) {
		t.Fatal("interval passed but no push")
	}
	// Interval not passed, no deltas: no.
	if ShouldPushSnapshot(100_000, 121_000, 120, false) {
		t.Fatal("early push with no deltas")
	}
	// Deltas + the 5-minute floor (with a previous push): yes.
	if !ShouldPushSnapshot(100_000, 100_000+5*60*1000, 120, true) {
		t.Fatal("deltas past the floor but no push")
	}
	// Deltas below the floor (with a previous push): no.
	if ShouldPushSnapshot(100_000, 160_000, 120, true) {
		t.Fatal("deltas below the floor pushed")
	}
	// Interval <= 0: manual only.
	if ShouldPushSnapshot(0, 1<<40, 0, true) {
		t.Fatal("zero interval should never auto-push")
	}
}

func TestWithoutSyncKeys(t *testing.T) {
	items := []Item{
		{ContentType: "text", Content: "a", Timestamp: 1},
		{ContentType: "text", Content: "b", Timestamp: 2},
	}
	skipped := map[string]bool{SyncKeyFor(items[0]): true}
	out := WithoutSyncKeys(items, skipped)
	if len(out) != 1 || out[0].Content != "b" {
		t.Fatalf("out = %+v", out)
	}
}

func TestNormalizeItemImageLimit(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, make([]byte, MaxSyncImageBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	item := NormalizeItem(Item{ContentType: "image", Content: big, Timestamp: 1})
	if item.ContentType != "" {
		t.Fatal("oversized image should drop")
	}
	missing := NormalizeItem(Item{ContentType: "image", Content: filepath.Join(dir, "nope.png"), Timestamp: 1})
	if missing.ContentType != "" {
		t.Fatal("missing image file should drop")
	}
	ok := filepath.Join(dir, "ok.png")
	if err := os.WriteFile(ok, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept := NormalizeItem(Item{ContentType: "image", Content: ok, Timestamp: 1})
	if kept.ContentType != "image" {
		t.Fatal("small image dropped")
	}
	// Data URLs are not files: kept.
	dataURL := NormalizeItem(Item{ContentType: "image", Content: "data:image/png;base64,aaaa", Timestamp: 1})
	if dataURL.ContentType != "image" {
		t.Fatal("data url image dropped")
	}
}

func openMem(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
