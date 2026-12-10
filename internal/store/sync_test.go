package store

import "testing"

func TestTombstoneUpsertMax(t *testing.T) {
	s := openMem(t)
	if err := s.RecordTombstone("text", 42, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordTombstone("text", 42, 500); err != nil {
		t.Fatal(err)
	}
	got, err := s.TombstonesSince(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].DeletedAt != 1000 {
		t.Fatalf("tombstones = %+v, want one at 1000 (MAX semantics)", got)
	}
	// A different content type is a different row.
	if err := s.RecordTombstone("image", 42, 900); err != nil {
		t.Fatal(err)
	}
	got, _ = s.TombstonesSince(0)
	if len(got) != 2 {
		t.Fatalf("tombstones = %d, want 2", len(got))
	}
}

func TestTombstonesSince(t *testing.T) {
	s := openMem(t)
	_ = s.RecordTombstone("text", 1, 100)
	_ = s.RecordTombstone("text", 2, 200)
	_ = s.RecordTombstone("text", 3, 300)
	got, err := s.TombstonesSince(150)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ContentHash != 2 || got[1].ContentHash != 3 {
		t.Fatalf("since 150 = %+v, want hashes 2,3", got)
	}
}

func TestLocalSyncIndexReplace(t *testing.T) {
	s := openMem(t)
	if err := s.ReplaceLocalSyncIndex(map[string]string{"text:1": "aaa", "text:2": "bbb"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LocalSyncIndex()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["text:1"] != "aaa" || got["text:2"] != "bbb" {
		t.Fatalf("index = %v", got)
	}
	// Replace is a full swap, not an upsert.
	if err := s.ReplaceLocalSyncIndex(map[string]string{"text:1": "ccc"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.LocalSyncIndex()
	if len(got) != 1 || got["text:1"] != "ccc" {
		t.Fatalf("index after replace = %v", got)
	}
}

func TestDeleteRecordsTombstone(t *testing.T) {
	s := openMem(t)
	id, err := s.Insert(&Entry{
		ContentType: "text", Content: "gone soon", Preview: "gone soon",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1, ContentHash: CalcTextHash("gone soon"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(id); err != nil {
		t.Fatal(err)
	}
	got, err := s.TombstonesSince(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ContentHash != CalcTextHash("gone soon") || got[0].ContentType != "text" {
		t.Fatalf("tombstones after delete = %+v", got)
	}
	// An entry with no hash leaves no tombstone.
	id2, _ := s.Insert(&Entry{ContentType: "image", Content: "/tmp/x.png", Preview: "x"})
	if err := s.Delete(id2); err != nil {
		t.Fatal(err)
	}
	got, _ = s.TombstonesSince(0)
	if len(got) != 1 {
		t.Fatalf("hashless delete added a tombstone: %+v", got)
	}
}
