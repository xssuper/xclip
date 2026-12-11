package store

import (
	"database/sql"
	"errors"
)

// SettingGet returns one settings value.
func (s *Store) SettingGet(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return value, true, nil
}

// SettingSet writes one settings value.
func (s *Store) SettingSet(key, value string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO settings (key, value) VALUES (?,?)`, key, value)
	return err
}

// SettingsAll returns every settings row.
func (s *Store) SettingsAll() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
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

// SetSettingForTest writes a settings row directly (tests seed settings
// before boot).
func (s *Store) SetSettingForTest(key, value string) error {
	return s.SettingSet(key, value)
}
