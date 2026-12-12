// Package imps imports clipboard history from other managers' databases —
// Ditto on Windows (its Main table), Maccy on macOS (ZHISTORYITEM, P6). It
// reads the source read-only, detects each row's content type with the same
// classifier the capture pipeline uses, dedups against the existing library
// by content, and inserts what is new. Ported from the original's
// services/importers (ditto.rs + mod.rs) minus the group/sticky/shortcut
// machinery the rewrite does not model.
package imps

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"xclip/internal/clipops"
	"xclip/internal/store"
)

// Source is one discovered import candidate.
type Source struct {
	Name       string
	Path       string
	ModifiedAt int64
}

// Report is the outcome of one import.
type Report struct {
	Source      string
	Scanned     int
	Imported    int
	Duplicates  int
	Unsupported int
	Failed      int
	Warnings    []string
}

const pageSize = 250

// openReadOnly opens a sqlite database read-only (Ditto keeps it open, and an
// encrypted Ditto database simply fails to open — reported, not fatal).
func openReadOnly(path string) (*sql.DB, error) {
	// A file: URI is the only form modernc/sqlite reads options from — the bare
	// "path?_mode=ro" had _mode silently IGNORED, so the "read-only" open
	// created the file when missing and accepted writes (Ditto keeping its own
	// lock was the whole point of read-only).
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?mode=ro")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// uriPath percent-encodes the characters that would end the URI's path (a
// Ditto database under a folder named "what?" used to fail to open).
func uriPath(path string) string {
	return strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(filepath.ToSlash(path))
}

// hasTable reports whether a table exists (case-insensitive, as sqlite_master
// names them).
func hasTable(db *sql.DB, table string) bool {
	var exists int
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=? COLLATE NOCASE)`, table).Scan(&exists)
	return err == nil && exists == 1
}

// hasColumns reports whether a table has every named column.
func hasColumns(db *sql.DB, table string, cols ...string) bool {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%q)", table))
	if err != nil {
		return false
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false
		}
		have[strings.ToLower(name)] = true
	}
	for _, c := range cols {
		if !have[strings.ToLower(c)] {
			return false
		}
	}
	return true
}

// CanImport reports whether path is a Ditto database this importer reads: it
// opens read-only and its Main table carries the columns the import needs.
func CanImport(path string) bool {
	db, err := openReadOnly(path)
	if err != nil {
		return false
	}
	defer db.Close()
	return hasTable(db, "Main") && hasColumns(db, "Main", "lID", "mText")
}

// dittoCandidatePaths are the Windows locations XClip probes for Ditto.db
// (importers/mod.rs default_import_source_paths), in probe order.
func dittoCandidatePaths() []string {
	var out []string
	add := func(base string, parts ...string) {
		if base == "" {
			return
		}
		out = append(out, filepath.Join(append([]string{base}, parts...)...))
	}
	add(os.Getenv("APPDATA"), "Ditto", "Ditto.db")
	add(os.Getenv("LOCALAPPDATA"), "Ditto_WindowsApp", "Ditto.db")
	add(os.Getenv("LOCALAPPDATA"), "Ditto_ChocolateyApp", "Ditto.db")
	add(os.Getenv("ProgramFiles"), "Ditto", "Ditto.db")
	add(os.Getenv("ProgramFiles(x86)"), "Ditto", "Ditto.db")
	add(os.Getenv("ChocolateyInstall"), "lib", "ditto", "tools", "Ditto.db")
	return out
}

// DiscoverSources probes the known Ditto locations and returns the readable
// ones, newest first. roots overrides the environment lookup (tests inject a
// temp tree); with roots set, each root is probed for Ditto/Ditto.db.
func DiscoverSources(roots ...string) []Source {
	paths := dittoCandidatePaths()
	if len(roots) > 0 {
		paths = nil
		for _, r := range roots {
			paths = append(paths, filepath.Join(r, "Ditto", "Ditto.db"))
		}
	}
	var out []Source
	seen := map[string]bool{}
	for _, p := range paths {
		key := strings.ToLower(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		if !CanImport(p) {
			continue
		}
		out = append(out, Source{Name: "Ditto", Path: p, ModifiedAt: info.ModTime().UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModifiedAt > out[j].ModifiedAt })
	return out
}

// dittoRow is one Main-table row the importer reads.
type dittoRow struct {
	id        int64
	timestamp int64
	text      string
	pinned    bool
}

// Import reads a Ditto database and inserts its entries into the library.
// Rows are walked in lID order (paged); each row's text is classified, made
// into an entry, deduped against the library by content (a duplicate counts
// and is skipped), and inserted. onProgress, when set, receives the running
// report after each page.
func Import(s *store.Store, dataDir, path string, onProgress func(Report)) (Report, error) {
	rep := Report{Source: "Ditto"}
	db, err := openReadOnly(path)
	if err != nil {
		return rep, fmt.Errorf("imps: open %s: %w", path, err)
	}
	defer db.Close()
	if !hasTable(db, "Main") {
		return rep, fmt.Errorf("imps: %s has no Main table", path)
	}
	fallback := sourceModifiedMS(path)
	maxID := maxLID(db)
	// Ditto's group nodes live in the same table; they are containers, not
	// clipboard entries (older schemas have no bIsGroup column at all).
	groupFilter := ""
	if hasColumns(db, "Main", "bIsGroup") {
		groupFilter = " AND COALESCE(bIsGroup,0) = 0"
	}

	cursor := int64(0)
	for {
		rows, err := db.Query(`SELECT lID, COALESCE(lDate,0), COALESCE(mText,''), COALESCE(lDontAutoDelete,0)
			FROM Main WHERE lID > ?`+groupFilter+` ORDER BY lID ASC LIMIT ?`, cursor, pageSize)
		if err != nil {
			return rep, fmt.Errorf("imps: read Main: %w", err)
		}
		var page []dittoRow
		for rows.Next() {
			var r dittoRow
			var pinned int
			if err := rows.Scan(&r.id, &r.timestamp, &r.text, &pinned); err != nil {
				rows.Close()
				return rep, fmt.Errorf("imps: scan row: %w", err)
			}
			r.pinned = pinned != 0
			r.timestamp = normalizeTimestamp(r.timestamp, fallback, maxID, r.id)
			page = append(page, r)
		}
		rows.Close()
		// A scan that stopped early (a locked or corrupt page) must not look
		// like a clean, shorter import.
		if err := rows.Err(); err != nil {
			return rep, fmt.Errorf("imps: read Main: %w", err)
		}
		if len(page) == 0 {
			break
		}
		for _, r := range page {
			cursor = r.id
			rep.Scanned++
			importOne(s, &rep, r, dataDir)
		}
		if onProgress != nil {
			onProgress(rep)
		}
		if len(page) < pageSize {
			break
		}
	}
	return rep, nil
}

// importOne classifies one row and inserts or dedups it.
func importOne(s *store.Store, rep *Report, r dittoRow, dataDir string) {
	text := clipops.NormalizeLineEndings(r.text)
	if strings.TrimSpace(text) == "" {
		rep.Unsupported++
		return
	}
	contentType := clipops.DetectContentType(text)
	// Dedup against the library by the pipeline's own rule (the text family is
	// one kind, so a row already stored as code does not come in again as
	// text). A lookup that fails is reported, not treated as "not a duplicate".
	dup, err := clipops.DuplicateInLibrary(s, text, contentType, nil)
	if err != nil {
		rep.Failed++
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("lID %d: dedup lookup: %v", r.id, err))
		return
	}
	if dup {
		rep.Duplicates++
		return
	}
	html := (*string)(nil)
	entry := store.Entry{
		ContentType: contentType,
		Content:     text,
		Preview:     clipops.BuildEntryPreview(contentType, text, html),
		SourceApp:   "Ditto",
		Timestamp:   r.timestamp,
		CreatedAt:   r.timestamp,
		SortAt:      r.timestamp,
		IsPinned:    r.pinned,
		// The pipeline stamps the hash on every row it writes; an imported row
		// without one is invisible to the hash-based dedup, so the same text
		// copied again came in a second time.
		ContentHash: store.CalcTextHash(text),
	}
	if _, err := s.Insert(&entry); err != nil {
		rep.Failed++
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("lID %d: %v", r.id, err))
		return
	}
	rep.Imported++
}

func sourceModifiedMS(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return time.Now().UnixMilli()
	}
	return info.ModTime().UnixMilli()
}

func maxLID(db *sql.DB) int64 {
	var max int64
	_ = db.QueryRow(`SELECT COALESCE(MAX(lID),0) FROM Main`).Scan(&max)
	return max
}

// normalizeTimestamp is Ditto's lDate when present and sane, else a fallback
// derived from the source's mtime and the row's position (importers/ditto.rs
// normalize_timestamp).
func normalizeTimestamp(raw, fallback, maxID, id int64) int64 {
	if raw > 0 {
		return raw
	}
	if fallback <= 0 {
		return raw
	}
	gap := maxID - id
	if gap < 0 {
		gap = 0
	}
	return fallback - gap
}
