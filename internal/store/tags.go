package store

import "encoding/json"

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

// tagsJSON encodes tags the way TieZ stores the tags column (a JSON array,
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
