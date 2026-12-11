package imps

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"xclip/internal/store"
)

// makeDittoDB builds a minimal Ditto database at path with the given rows
// (lID, lDate, mText, lDontAutoDelete).
func makeDittoDB(t *testing.T, path string, rows [][4]any) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Main (
		lID INTEGER PRIMARY KEY, lDate INTEGER, mText TEXT,
		lDontAutoDelete INTEGER DEFAULT 0, bIsGroup INTEGER DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO Main (lID,lDate,mText,lDontAutoDelete) VALUES (?,?,?,?)`,
			r[0], r[1], r[2], r[3]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCanImport(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "Ditto.db")
	makeDittoDB(t, good, [][4]any{{1, 1000, "hello", 0}})
	if !CanImport(good) {
		t.Fatal("a Main-table database should be importable")
	}
	empty := filepath.Join(dir, "empty.db")
	db, err := sql.Open("sqlite", empty)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if CanImport(empty) {
		t.Fatal("an empty database should not be importable")
	}
	if CanImport(filepath.Join(dir, "missing.db")) {
		t.Fatal("a missing file should not be importable")
	}
}

func TestImportDedups(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// An existing entry the import will collide with.
	if _, err := s.Insert(&store.Entry{
		ContentType: "text", Content: "already here", Preview: "already here",
		SourceApp: "x", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "Ditto.db")
	makeDittoDB(t, src, [][4]any{
		{1, 1000, "already here", 0}, // duplicate
		{2, 2000, "brand new", 0},    // new
	})
	rep, err := Import(s, dir, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Imported != 1 || rep.Duplicates != 1 {
		t.Fatalf("report = %+v, want Imported=1 Duplicates=1", rep)
	}
	if rep.Scanned != 2 {
		t.Fatalf("scanned = %d, want 2", rep.Scanned)
	}
}

func TestImportDetectsTypes(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	src := filepath.Join(dir, "Ditto.db")
	makeDittoDB(t, src, [][4]any{
		{1, 1000, "https://example.com/page", 0},
		{2, 2000, "just some text", 0},
	})
	if _, err := Import(s, dir, src, nil); err != nil {
		t.Fatal(err)
	}
	entries, _, err := s.List(store.ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	byContent := map[string]string{}
	for _, e := range entries {
		byContent[e.Content] = e.ContentType
	}
	if got := byContent["https://example.com/page"]; got != "url" {
		t.Fatalf("url row type = %q, want url", got)
	}
	if got := byContent["just some text"]; got != "text" {
		t.Fatalf("text row type = %q, want text", got)
	}
}

func TestDiscoverSources(t *testing.T) {
	dir := t.TempDir()
	dittoDir := filepath.Join(dir, "Ditto")
	if err := os.MkdirAll(dittoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	makeDittoDB(t, filepath.Join(dittoDir, "Ditto.db"), [][4]any{{1, 1, "x", 0}})
	// A non-Ditto sqlite in the same tree must not be discovered.
	db, err := sql.Open("sqlite", filepath.Join(dir, "other.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	sources := DiscoverSources(dir)
	if len(sources) != 1 {
		t.Fatalf("sources = %+v, want one Ditto", sources)
	}
	if sources[0].Name != "Ditto" {
		t.Fatalf("source name = %q", sources[0].Name)
	}
	if sources[0].ModifiedAt <= 0 {
		t.Fatal("source ModifiedAt not set")
	}
}

func TestImportProgress(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	src := filepath.Join(dir, "Ditto.db")
	var rows [][4]any
	for i := 1; i <= 5; i++ {
		rows = append(rows, [4]any{int64(i), int64(1000 * i), "entry text", 0})
	}
	makeDittoDB(t, src, rows)
	var calls int
	if _, err := Import(s, dir, src, func(Report) { calls++ }); err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Fatal("onProgress never called")
	}
}
