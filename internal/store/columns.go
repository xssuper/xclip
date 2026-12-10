package store

import "strings"

// addedColumn recognises an `ALTER TABLE x ADD COLUMN y ...` statement and
// returns (table, column). SQLite rejects a duplicate column, so the migration
// runner skips adds whose column already exists.
func addedColumn(stmt string) (table, column string, ok bool) {
	trimmed := strings.TrimSpace(stmt)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "ALTER TABLE ") {
		return "", "", false
	}
	rest := trimmed[len("ALTER TABLE "):]
	fields := strings.Fields(rest)
	if len(fields) < 4 {
		return "", "", false
	}
	table = fields[0]
	if !strings.EqualFold(fields[1], "ADD") || !strings.EqualFold(fields[2], "COLUMN") {
		return "", "", false
	}
	column = fields[3]
	return table, strings.Trim(column, "("), true
}
