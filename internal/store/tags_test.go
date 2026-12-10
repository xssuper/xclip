package store

import "testing"

func TestTagInfoCounts(t *testing.T) {
	s := openMem(t)
	base := int64(1000)
	for i, tags := range [][]string{
		{"work", "urgent"},
		{"work"},
		{"personal"},
	} {
		e := textEntry("c", "p", base+int64(i))
		id, err := s.Insert(&Entry{
			ContentType: e.ContentType, Content: e.Content, SourceApp: e.SourceApp,
			Timestamp: e.Timestamp, CreatedAt: e.Timestamp, SortAt: e.SortAt,
			Preview: e.Preview, Tags: tags,
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = id
	}
	// Default tags from migration 4 exist with zero counts.
	info, err := s.TagInfo()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]TagInfo{}
	for _, ti := range info {
		counts[ti.Name] = ti
	}
	for name, want := range map[string]int{"work": 2, "urgent": 1, "personal": 1, "sensitive": 0, "密码": 0} {
		got, ok := counts[name]
		if !ok {
			t.Fatalf("tag %q missing from TagInfo (have %v)", name, counts)
		}
		if got.Count != want {
			t.Fatalf("tag %q count = %d, want %d", name, got.Count, want)
		}
	}
}
