package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func openMem(t *testing.T) *Store {
	t.Helper()
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func openFile(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenCreatesSchema(t *testing.T) {
	for name, open := range map[string]func(*testing.T) *Store{
		"memory": openMem,
		"file":   openFile,
	} {
		s := open(t)
		for _, table := range []string{
			"clipboard_history", "settings", "entry_tags", "saved_tags",
			"cloud_sync_tombstones", "cloud_sync_local_index", "schema_migrations",
		} {
			var n int
			err := s.db.QueryRow(
				"SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&n)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if n != 1 {
				t.Fatalf("%s: table %s missing", name, table)
			}
		}
	}
}

func TestMigrationsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xclip.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	var n int
	if err := s2.db.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 20 {
		t.Fatalf("schema_migrations rows = %d, want 20 (XClip migration count)", n)
	}
}

func TestColumnsMatchXClip(t *testing.T) {
	s := openMem(t)
	rows, err := s.db.Query("PRAGMA table_info(clipboard_history)")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	want := []string{
		"id", "content_type", "content", "html_content", "source_app", "source_app_path",
		"timestamp", "preview", "is_pinned", "content_hash", "tags", "note", "use_count",
		"item_hotkey", "item_hotkey_global", "last_used_at", "created_at", "sort_at",
		"move_to_group_hotkey", "move_to_group_hotkey_global", "is_external",
		"pinned_order", "tags_updated_at",
	}
	for _, name := range want {
		if !got[name] {
			t.Fatalf("clipboard_history missing column %q", name)
		}
	}
}
