package store

// Sync storage: tombstones (deletions that travel to peers) and the local
// sync index (the digest of everything this device last pushed, so the next
// push only sends deltas). Both tables pre-exist in the schema (migrations
// 7 and 8, byte-compatible with XClip's); this file is their API.

import (
	"fmt"
	"strings"
)

// Tombstone is one deleted content's marker: peers delete the same key.
type Tombstone struct {
	ContentType string
	ContentHash int64
	DeletedAt   int64
}

// RecordTombstone marks a deletion, keeping the newest deleted_at (XClip's
// INSERT ... DO UPDATE SET deleted_at = MAX(...) semantics).
func (s *Store) RecordTombstone(contentType string, hash, at int64) error {
	_, err := s.db.Exec(`
		INSERT INTO cloud_sync_tombstones (content_type, content_hash, deleted_at)
		VALUES (?,?,?)
		ON CONFLICT(content_type, content_hash)
		DO UPDATE SET deleted_at = MAX(cloud_sync_tombstones.deleted_at, excluded.deleted_at)`,
		contentType, hash, at)
	if err != nil {
		return fmt.Errorf("store: record tombstone: %w", err)
	}
	return nil
}

// TombstonesSince lists deletions at or after the given time, oldest first.
func (s *Store) TombstonesSince(since int64) ([]Tombstone, error) {
	rows, err := s.db.Query(`
		SELECT content_type, content_hash, deleted_at FROM cloud_sync_tombstones
		WHERE deleted_at >= ? ORDER BY deleted_at`, since)
	if err != nil {
		return nil, fmt.Errorf("store: tombstones since: %w", err)
	}
	defer rows.Close()
	var out []Tombstone
	for rows.Next() {
		var t Tombstone
		if err := rows.Scan(&t.ContentType, &t.ContentHash, &t.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LocalSyncIndex is the sync_key → digest map of everything this device last
// pushed; the delta stage diffs against it.
func (s *Store) LocalSyncIndex() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT sync_key, digest FROM cloud_sync_local_index`)
	if err != nil {
		return nil, fmt.Errorf("store: local sync index: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ReplaceLocalSyncIndex swaps the whole index in one transaction (the pushed
// set replaces what was pushed before).
func (s *Store) ReplaceLocalSyncIndex(m map[string]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM cloud_sync_local_index`); err != nil {
		return err
	}
	for k, v := range m {
		if _, err := tx.Exec(`INSERT INTO cloud_sync_local_index (sync_key, digest) VALUES (?,?)`, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// recordTombstoneForEntry is Delete's hook: a hashed entry's deletion travels
// to peers as a tombstone. Entries without a hash (image paths, session
// entries) leave none, as XClip's does.
func (s *Store) recordTombstoneForEntry(e Entry, at int64) error {
	if e.ContentHash == 0 || e.ContentType == "" {
		return nil
	}
	return s.RecordTombstone(e.ContentType, e.ContentHash, at)
}

// entryHash loads the hash Delete needs before the row goes (the Get path
// would re-read every column; this reads the two it keys on).
func (s *Store) entryHash(id int64) (string, int64, error) {
	var ct string
	var hash int64
	err := s.db.QueryRow(`SELECT content_type, content_hash FROM clipboard_history WHERE id=?`, id).Scan(&ct, &hash)
	if err != nil {
		return "", 0, err
	}
	return ct, hash, nil
}

// PurgeTombstone drops the (type, hash) tombstone once a live item with the
// same key arrived at or after its deletion time (the deletion is history).
func (s *Store) PurgeTombstone(contentType string, hash, at int64) error {
	_, err := s.db.Exec(`DELETE FROM cloud_sync_tombstones
		WHERE content_type=? AND content_hash=? AND deleted_at <= ?`, contentType, hash, at)
	return err
}

// tombstonePurge deletes tombstones older than the cutoff (peers have all
// seen them); XClip purges on snapshot push.
// PurgeTombstones deletes tombstones older than the cutoff (peers have all
// seen them by then). XClip's snapshot push calls it so cloud_sync_tombstones
// does not grow without bound.
func (s *Store) PurgeTombstones(before int64) (int64, error) {
	return s.tombstonePurge(before)
}

func (s *Store) tombstonePurge(before int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM cloud_sync_tombstones WHERE deleted_at < ?`, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

var _ = strings.TrimSpace
