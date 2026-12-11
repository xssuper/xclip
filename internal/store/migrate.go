package store

import (
	"database/sql"
	"fmt"
)

// migration is one schema step, ported from tiez-clipboard's
// src-tauri/src/infrastructure/repository/migrations.rs. Version numbers and
// effects match so both apps read the same schema_migrations.
type migration struct {
	version int
	stmts   []string
}

// migrations runs in version order. Column adds are guarded by the same
// has_column checks Rust does, folded into the statements below with
// CREATE TABLE IF NOT EXISTS + ALTER ... ADD COLUMN executed defensively:
// SQLite errors on a duplicate column, so each add checks first (see run).
var migrations = []migration{
	{1, []string{
		`CREATE TABLE IF NOT EXISTS clipboard_history (
			id INTEGER PRIMARY KEY,
			content_type TEXT NOT NULL,
			content TEXT NOT NULL,
			source_app TEXT NOT NULL,
			timestamp INTEGER NOT NULL,
			preview TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
	}},
	{2, []string{
		`ALTER TABLE clipboard_history ADD COLUMN is_pinned INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN tags TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE clipboard_history ADD COLUMN use_count INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN pinned_order INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN content_hash INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN html_content TEXT`,
	}},
	{3, []string{
		`ALTER TABLE clipboard_history ADD COLUMN is_external INTEGER NOT NULL DEFAULT 0`,
	}},
	{4, []string{
		`CREATE TABLE IF NOT EXISTS saved_tags (
			name TEXT PRIMARY KEY,
			color TEXT
		)`,
		`INSERT OR IGNORE INTO saved_tags (name) VALUES ('sensitive')`,
		`INSERT OR IGNORE INTO saved_tags (name) VALUES ('密码')`,
	}},
	{5, []string{
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_pinned_order_time
			ON clipboard_history (is_pinned, pinned_order, timestamp)`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_type_hash
			ON clipboard_history (content_type, content_hash)`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_timestamp
			ON clipboard_history (timestamp)`,
	}},
	{6, []string{
		`CREATE TABLE IF NOT EXISTS entry_tags (
			entry_id INTEGER NOT NULL,
			tag TEXT NOT NULL,
			PRIMARY KEY (entry_id, tag)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_entry_tags_tag ON entry_tags (tag)`,
		`CREATE INDEX IF NOT EXISTS idx_entry_tags_entry ON entry_tags (entry_id)`,
	}},
	{7, []string{
		`CREATE TABLE IF NOT EXISTS cloud_sync_tombstones (
			content_type TEXT NOT NULL,
			content_hash INTEGER NOT NULL,
			deleted_at INTEGER NOT NULL,
			PRIMARY KEY (content_type, content_hash)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cloud_sync_tombstones_deleted_at
			ON cloud_sync_tombstones (deleted_at)`,
	}},
	{8, []string{
		`CREATE TABLE IF NOT EXISTS cloud_sync_local_index (
			sync_key TEXT PRIMARY KEY,
			digest TEXT NOT NULL
		)`,
	}},
	{9, []string{
		`ALTER TABLE clipboard_history ADD COLUMN source_app_path TEXT`,
	}},
	{10, []string{
		`INSERT OR IGNORE INTO settings (key, value) VALUES ('cloud_sync_content_prefs', '{"text":true,"image":true,"file_path":true,"emoji":true}')`,
	}},
	{11, []string{
		`ALTER TABLE clipboard_history ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
	}},
	{12, []string{
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_list_order
			ON clipboard_history (is_pinned DESC, pinned_order DESC, timestamp DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_type_list_order
			ON clipboard_history (content_type, is_pinned DESC, pinned_order DESC, timestamp DESC, id DESC)`,
	}},
	{13, []string{
		`ALTER TABLE clipboard_history ADD COLUMN item_hotkey TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE clipboard_history ADD COLUMN item_hotkey_global INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN last_used_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN move_to_group_hotkey TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE clipboard_history ADD COLUMN move_to_group_hotkey_global INTEGER NOT NULL DEFAULT 0`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_last_used_at
			ON clipboard_history (last_used_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_item_hotkey
			ON clipboard_history (item_hotkey) WHERE item_hotkey <> ''`,
	}},
	{14, []string{
		`ALTER TABLE clipboard_history ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clipboard_history ADD COLUMN sort_at INTEGER NOT NULL DEFAULT 0`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_sort_order
			ON clipboard_history (is_pinned DESC, sort_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_type_sort_order
			ON clipboard_history (content_type, is_pinned DESC, sort_at DESC, id DESC)`,
		`UPDATE clipboard_history SET created_at = timestamp, sort_at = timestamp
			WHERE created_at = 0 OR sort_at = 0`,
	}},
	{15, []string{
		`ALTER TABLE clipboard_history ADD COLUMN tags_updated_at INTEGER NOT NULL DEFAULT 0`,
	}},
	// 16–19 in XClip are settings-row repairs (sound volume scale, rich-paste
	// hotkey removals, preview rewrites). They touch settings values, not
	// schema; a fresh database needs no repair, so they are no-ops here and
	// still recorded, keeping version numbers aligned for a shared DB.
	{16, nil},
	{17, nil},
	{18, nil},
	{19, nil},
	{20, []string{
		`CREATE INDEX IF NOT EXISTS idx_clipboard_history_recent
			ON clipboard_history (sort_at DESC, id DESC)`,
	}},
}

// migrate brings the schema up to date and records every version, exactly
// like run_migrations in migrations.rs.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("store: schema_migrations: %w", err)
	}
	var current int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("store: migration version: %w", err)
	}
	for _, m := range migrations {
		if current >= m.version {
			continue
		}
		if err := s.runMigration(m); err != nil {
			return fmt.Errorf("store: migration %d: %w", m.version, err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, m.version); err != nil {
			return fmt.Errorf("store: record migration %d: %w", m.version, err)
		}
	}
	return nil
}

// runMigration executes one migration's statements. ADD COLUMN statements are
// skipped when the column already exists (the Rust code checks has_column the
// same way), so re-running a partially applied migration is safe.
func (s *Store) runMigration(m migration) error {
	for _, stmt := range m.stmts {
		if err := s.execIfNewColumn(stmt); err != nil {
			return err
		}
	}
	return nil
}

// execIfNewColumn runs stmt, except an ALTER TABLE ... ADD COLUMN whose column
// is already present (SQLite has no IF NOT EXISTS for columns).
func (s *Store) execIfNewColumn(stmt string) error {
	if table, column, ok := addedColumn(stmt); ok {
		exists, err := s.hasColumn(table, column)
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
	}
	_, err := s.db.Exec(stmt)
	return err
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
