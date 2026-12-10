package store

import "testing"

// P1: RenameTag when an entry carries BOTH old and new tags -> UNIQUE collision?
func TestProbeRenameCollision(t *testing.T) {
	s := openMem(t)
	id, _ := s.Insert(&Entry{ContentType: "text", Content: "x", Preview: "x", Timestamp: 1, CreatedAt: 1, SortAt: 1, Tags: []string{"old", "new"}})
	_ = s.CreateTag("old")
	_ = s.CreateTag("new")
	err := s.RenameTag("old", "new")
	t.Logf("RenameTag(old,new) err = %v", err)
	e, _ := s.Get(id)
	t.Logf("tags after = %v", e.Tags)
}

// P2: DeleteTagFromAll stale denormalised column (entry loses its only tag).
func TestProbeDeleteStaleColumn(t *testing.T) {
	s := openMem(t)
	id, _ := s.Insert(&Entry{ContentType: "text", Content: "x", Preview: "x", Timestamp: 1, CreatedAt: 1, SortAt: 1, Tags: []string{"gone"}})
	_ = s.CreateTag("gone")
	_, _ = s.DeleteTagFromAll("gone")
	e, _ := s.Get(id)
	t.Logf("Get tags after delete-all = %v (want empty)", e.Tags)
	rows, _ := s.db.Query("SELECT tags FROM clipboard_history WHERE id=?", id)
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		t.Logf("raw column = %q", v)
	}
	rows.Close()
}
