package store

import (
	"encoding/json"
	"strings"
)

// TagInfo is one saved tag with its entry count.
type TagInfo struct {
	Name  string
	Color string
	Count int
}

// TagInfo lists every saved tag (saved_tags) with how many entries carry it.
// Tags used by entries but absent from saved_tags are included too, so the
// tag UI never loses a tag.
func (s *Store) TagInfo() ([]TagInfo, error) {
	rows, err := s.db.Query(`
		SELECT st.name, COALESCE(st.color, ''),
			(SELECT COUNT(*) FROM entry_tags et WHERE et.tag = st.name)
		FROM saved_tags st
		UNION
		SELECT et.tag, '',
			(SELECT COUNT(*) FROM entry_tags et2 WHERE et2.tag = et.tag)
		FROM entry_tags et
		WHERE et.tag NOT IN (SELECT name FROM saved_tags)
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagInfo
	for rows.Next() {
		var ti TagInfo
		if err := rows.Scan(&ti.Name, &ti.Color, &ti.Count); err != nil {
			return nil, err
		}
		out = append(out, ti)
	}
	return out, rows.Err()
}

// SetTagColor stores a tag's colour.
func (s *Store) SetTagColor(name, color string) error {
	_, err := s.db.Exec(`INSERT INTO saved_tags (name, color) VALUES (?,?)
		ON CONFLICT(name) DO UPDATE SET color=excluded.color`, name, color)
	return err
}

// tagsJSON encodes tags the way XClip stores the tags column (a JSON array,
// "[]" when empty).
func tagsJSON(tags []string) string {
	if len(tags) == 0 {
		return "[]"
	}
	out, err := json.Marshal(tags)
	if err != nil {
		return "[]"
	}
	return string(out)
}

// CreateTag adds a saved tag (idempotent).
func (s *Store) CreateTag(name string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO saved_tags (name) VALUES (?)`, name)
	return err
}

// RenameTag renames a tag everywhere: saved_tags and every entry_tags row.
func (s *Store) RenameTag(oldName, newName string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Merge into an existing target row when there is one; otherwise rename.
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM saved_tags WHERE name=?`, newName).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		if _, err := tx.Exec(`DELETE FROM saved_tags WHERE name=?`, oldName); err != nil {
			return err
		}
	} else if _, err := tx.Exec(`UPDATE saved_tags SET name=? WHERE name=?`, newName, oldName); err != nil {
		return err
	}
	// Merge row by row: an entry carrying BOTH tags would hit the (entry_id, tag)
	// primary key on a blind UPDATE (the review's important #6 — the rename
	// silently failed). INSERT OR IGNORE the target, then drop the old rows
	// (XClip does the same).
	rows, err := tx.Query(`SELECT entry_id FROM entry_tags WHERE tag=?`, oldName)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO entry_tags (entry_id, tag) VALUES (?,?)`, id, newName); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM entry_tags WHERE entry_id=? AND tag=?`, id, oldName); err != nil {
			return err
		}
	}
	// The denormalised tags column on clipboard_history follows (XClip keeps
	// both in sync through refresh_entry_tags_json).
	if _, err := tx.Exec(`
		UPDATE clipboard_history
		SET tags = (SELECT COALESCE(
			'[' || GROUP_CONCAT('"' || tag || '"', ',') || ']',
			'[]')
		FROM entry_tags WHERE entry_tags.entry_id = clipboard_history.id)
		WHERE id IN (SELECT entry_id FROM entry_tags WHERE tag=?)`, newName); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteTagFromAll removes a tag from saved_tags and every entry, returning
// how many entries carried it.
func (s *Store) DeleteTagFromAll(name string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var affected int
	if err := tx.QueryRow(`SELECT COUNT(DISTINCT entry_id) FROM entry_tags WHERE tag=?`, name).Scan(&affected); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM saved_tags WHERE name=?`, name); err != nil {
		return 0, err
	}
	// Collect the affected ids BEFORE the delete: the refresh below keys on
	// entry_tags, and the deleted rows are gone from it (the review's minor
	// #14 — the tags column kept the stale JSON).
	rows, err := tx.Query(`SELECT DISTINCT entry_id FROM entry_tags WHERE tag=?`, name)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM entry_tags WHERE tag=?`, name); err != nil {
		return 0, err
	}
	if len(ids) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		if _, err := tx.Exec(`
			UPDATE clipboard_history
			SET tags = (SELECT COALESCE(
			'[' || GROUP_CONCAT('"' || tag || '"', ',') || ']',
			'[]')
			FROM entry_tags WHERE entry_tags.entry_id = clipboard_history.id)
			WHERE id IN (`+placeholders+`)`, args...); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return affected, nil
}

// GetEntriesByTag returns the entries carrying a tag.
func (s *Store) GetEntriesByTag(tag string) ([]Entry, error) {
	ids, err := s.idsByTag(tag)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(ids))
	for _, id := range ids {
		e, err := s.Get(id)
		if err != nil {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (s *Store) idsByTag(tag string) ([]int64, error) {
	rows, err := s.db.Query(`SELECT entry_id FROM entry_tags WHERE tag=? ORDER BY entry_id`, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// TagColors returns every saved tag's colour.
func (s *Store) TagColors() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT name, COALESCE(color, '') FROM saved_tags`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, color string
		if err := rows.Scan(&name, &color); err != nil {
			return nil, err
		}
		out[name] = color
	}
	return out, rows.Err()
}
