// Package store is the SQLite storage layer: the clipboard history, settings,
// tags and cloud-sync bookkeeping, on a schema byte-compatible with
// the original (same tables, columns and migration versions, so an old
// XClip database opens in the rewrite and vice versa).
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"

	_ "modernc.org/sqlite"
)

// Store owns one SQLite connection. Safe for concurrent use by multiple
// goroutines (database/sql pools; the writer path serialises on SQLite itself
// with WAL + busy_timeout).
type Store struct {
	db *sql.DB
}

var memorySerial atomic.Int64

// Open opens (creating when needed) the database at path. An empty path opens
// an in-memory database. The parent directory is created; migrations run to
// the latest version (20, matching XClip).
func Open(path string) (*Store, error) {
	if path != "" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("store: create data dir: %w", err)
			}
		}
	}
	dsn := path
	if dsn == "" {
		// A bare ":memory:" gives EVERY pool connection its own empty database
		// (measured: 394 of 400 concurrent Gets came back not-found). The
		// shared-cache DSN keeps one in-memory database for the whole pool.
		// A NAMED shared-cache database: a bare ":memory:" gives every pool
		// connection its own empty DB (measured: 394 of 400 concurrent Gets came
		// back not-found), but a FIXED name would make every Store in the process
		// share one database and leak rows between tests. The counter keeps each
		// Store's memory DB to itself; the last connection closing drops it.
		memorySerial.Add(1)
		dsn = "file:xclip-mem-" + strconv.FormatInt(memorySerial.Load(), 10) + "?mode=memory&cache=shared"
	} else {
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// modernc/sqlite serialises writes itself; more than one connection lets a
	// query run while another result set is still open (Get and List read tags
	// after scanning rows), which a single-connection pool would deadlock on.
	db.SetMaxOpenConns(4)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the raw connection for packages that need raw SQL (attachments,
// sync). Use it, do not duplicate the pool.
func (s *Store) DB() *sql.DB { return s.db }
