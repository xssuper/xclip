package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Entry is one clipboard history row, field-for-field XClip's ClipboardEntry
// (src-tauri/src/domain/models.rs) plus the columns migrations 13–15 added.
type Entry struct {
	ID                      int64
	ContentType             string // text | code | url | rich_text | image | file | video
	Content                 string
	HTMLContent             *string
	SourceApp               string
	SourceAppPath           *string
	Timestamp               int64
	CreatedAt               int64
	LastUsedAt              int64
	SortAt                  int64
	Preview                 string
	IsPinned                bool
	ContentHash             int64
	Tags                    []string
	Note                    string
	UseCount                int32
	IsExternal              bool
	PinnedOrder             int64
	ItemHotkey              string
	ItemHotkeyGlobal        bool
	MoveToGroupHotkey       string
	MoveToGroupHotkeyGlobal bool
	TagsUpdatedAt           int64

	// ImageHash is the in-flight content hash of a captured image (XClip's
	// PipelineContext.image_content_hash); it feeds ContentHash on persist and
	// is never stored as its own column.
	ImageHash int64
}

// ErrNotFound is returned by Get for a missing id.
var ErrNotFound = errors.New("store: entry not found")

const entryColumns = `id, content_type, content, html_content, source_app, source_app_path,
	timestamp, preview, is_pinned, content_hash, tags, note, use_count,
	item_hotkey, item_hotkey_global, last_used_at, created_at, sort_at,
	move_to_group_hotkey, move_to_group_hotkey_global, is_external, pinned_order, tags_updated_at`

// Insert stores a new entry (ID must be 0) and returns its id.
func (s *Store) Insert(e *Entry) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
		INSERT INTO clipboard_history (
			content_type, content, html_content, source_app, source_app_path,
			timestamp, preview, is_pinned, content_hash, tags, note, use_count,
			item_hotkey, item_hotkey_global, last_used_at, created_at, sort_at,
			move_to_group_hotkey, move_to_group_hotkey_global, is_external,
			pinned_order, tags_updated_at
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ContentType, e.Content, e.HTMLContent, e.SourceApp, e.SourceAppPath,
		e.Timestamp, e.Preview, b(e.IsPinned), e.ContentHash, tagsJSON(e.Tags), e.Note, e.UseCount,
		e.ItemHotkey, b(e.ItemHotkeyGlobal), e.LastUsedAt, e.CreatedAt, e.SortAt,
		e.MoveToGroupHotkey, b(e.MoveToGroupHotkeyGlobal), b(e.IsExternal),
		e.PinnedOrder, e.TagsUpdatedAt,
	)
	if err != nil {
		return 0, fmt.Errorf("store: insert: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	// XClip keeps entry_tags and the tags JSON column in sync (SetTags does
	// both); Insert honours e.Tags the same way so a captured entry's tags
	// survive a Get. Same transaction as the row: a failure here used to leave
	// the row behind with the tags column set and no entry_tags rows, which
	// every tag reader (List's tag filter, tagsForEntries, the sync upload)
	// reads as untagged.
	for _, tag := range e.Tags {
		if strings.TrimSpace(tag) == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO entry_tags (entry_id, tag) VALUES (?,?)`, id, tag); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// Update writes every mutable column of an existing entry back.
//
// The tags column AND the entry_tags table are written together: Get, the tag
// filter in List, tagsForEntries and the sync upload all read entry_tags, so a
// tags-only write to the column (the sync down-path and the privacy merge both
// go through here) left every other reader seeing the OLD tags — a remote tag
// edit never propagated and the "sensitive" tag privacy added was half-blind.
func (s *Store) Update(e *Entry) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
		UPDATE clipboard_history SET
			content_type=?, content=?, html_content=?, source_app=?, source_app_path=?,
			timestamp=?, preview=?, is_pinned=?, content_hash=?, tags=?, note=?, use_count=?,
			item_hotkey=?, item_hotkey_global=?, last_used_at=?, created_at=?, sort_at=?,
			move_to_group_hotkey=?, move_to_group_hotkey_global=?, is_external=?,
			pinned_order=?, tags_updated_at=?
		WHERE id=?`,
		e.ContentType, e.Content, e.HTMLContent, e.SourceApp, e.SourceAppPath,
		e.Timestamp, e.Preview, b(e.IsPinned), e.ContentHash, tagsJSON(e.Tags), e.Note, e.UseCount,
		e.ItemHotkey, b(e.ItemHotkeyGlobal), e.LastUsedAt, e.CreatedAt, e.SortAt,
		e.MoveToGroupHotkey, b(e.MoveToGroupHotkeyGlobal), b(e.IsExternal),
		e.PinnedOrder, e.TagsUpdatedAt, e.ID,
	)
	if err != nil {
		return fmt.Errorf("store: update: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM entry_tags WHERE entry_id=?`, e.ID); err != nil {
		return err
	}
	for _, tag := range e.Tags {
		if strings.TrimSpace(tag) == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO entry_tags (entry_id, tag) VALUES (?,?)`, e.ID, tag); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Delete removes an entry and its tag rows; its deletion is recorded as a
// tombstone so peers delete the same content (XClip's cloud_sync.rs delete
// path). One transaction: a crash between the steps used to leave orphan tag
// rows or a lost tombstone. An id that is not there is a no-op rather than an
// error.
func (s *Store) Delete(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteEntryTx(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteEntryTx deletes one entry inside an open transaction. The tombstone
// keys on the SYNC content hash, never on the stored content_hash: the local
// hash is a stablehash (CalcTextHash / ImageHashOf) while every synced item
// carries the FNV wire hash, so a tombstone written from the local hash never
// matched the copy a peer holds — the deletion did not travel, and the peer's
// next snapshot resurrected the entry here. An entry whose stored hash is 0
// (file/video paths, imports) is tombstoned too, which it was not before.
func deleteEntryTx(tx *sql.Tx, id int64) error {
	var ct, content string
	err := tx.QueryRow(`SELECT content_type, content FROM clipboard_history WHERE id=?`, id).Scan(&ct, &content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: delete lookup: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM clipboard_history WHERE id=?`, id); err != nil {
		return fmt.Errorf("store: delete: %w", err)
	}
	if hash, resolved := syncContentHash(ct, content); hash != 0 && resolved && ct != "" {
		// Same semantics as RecordTombstone: keep the LATER deletion time when a
		// peer already tombstoned this content.
		if _, err := tx.Exec(`INSERT INTO cloud_sync_tombstones (content_type, content_hash, deleted_at)
			VALUES (?,?,?)
			ON CONFLICT(content_type, content_hash)
			DO UPDATE SET deleted_at = MAX(cloud_sync_tombstones.deleted_at, excluded.deleted_at)`,
			ct, hash, nowMillis()); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM entry_tags WHERE entry_id=?`, id); err != nil {
		return err
	}
	return nil
}

// nowMillis is time.Now().UnixMilli (the tombstone clock).
func nowMillis() int64 { return time.Now().UnixMilli() }

// Get loads one entry with its tags. The history rows are closed before the
// tag query: modernc/sqlite serves a second query on the same connection only
// once the first result set is done (MaxOpenConns>1 still reuses one busy
// connection for the scan).
func (s *Store) Get(id int64) (Entry, error) {
	rows, err := s.db.Query(`SELECT `+entryColumns+` FROM clipboard_history WHERE id=?`, id)
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	var found bool
	if rows.Next() {
		found = true
		e, err = scanEntry(rows)
	}
	rowsErr := rows.Err()
	rows.Close()
	if err != nil {
		return Entry{}, err
	}
	if rowsErr != nil {
		return Entry{}, rowsErr
	}
	if !found {
		return Entry{}, ErrNotFound
	}
	tags, err := s.entryTags(id)
	if err != nil {
		return Entry{}, err
	}
	e.Tags = tags
	return e, nil
}

// SetPinned pins or unpins an entry, placing it at order within the pinned
// group (XClip's toggle_clipboard_pin semantics).
func (s *Store) SetPinned(id int64, pinned bool, order int64) error {
	_, err := s.db.Exec(`UPDATE clipboard_history SET is_pinned=?, pinned_order=? WHERE id=?`,
		b(pinned), order, id)
	if err != nil {
		return fmt.Errorf("store: set pinned: %w", err)
	}
	return nil
}

// BumpUse records one explicit use: the counter, the last-used time and the
// list ordering all move to at.
func (s *Store) BumpUse(id, at int64) error {
	_, err := s.db.Exec(`
		UPDATE clipboard_history
		SET use_count = use_count + 1, last_used_at = ?, sort_at = ?
		WHERE id=?`, at, at, id)
	if err != nil {
		return fmt.Errorf("store: bump use: %w", err)
	}
	return nil
}

// TouchSortAt moves an entry to the top of the list (the post-paste
// move-to-top policy) without touching use_count.
func (s *Store) TouchSortAt(id, at int64) error {
	_, err := s.db.Exec(`UPDATE clipboard_history SET sort_at = ? WHERE id=?`, at, id)
	if err != nil {
		return fmt.Errorf("store: touch sort: %w", err)
	}
	return nil
}

// TouchUse records a use WITHOUT moving the entry up the list (XClip's
// increment_use_count: use_count and last_used_at only — the sort order
// belongs to MoveToTopAfterPaste, not to every copy).
func (s *Store) TouchUse(id, at int64) error {
	_, err := s.db.Exec(`
		UPDATE clipboard_history
		SET use_count = use_count + 1, last_used_at = ?
		WHERE id=?`, at, id)
	if err != nil {
		return fmt.Errorf("store: touch use: %w", err)
	}
	return nil
}

// SetNote writes the free-text remark.
func (s *Store) SetNote(id int64, note string) error {
	_, err := s.db.Exec(`UPDATE clipboard_history SET note=? WHERE id=?`, note, id)
	if err != nil {
		return fmt.Errorf("store: set note: %w", err)
	}
	return nil
}

// SetTags replaces an entry's tags (entry_tags rows + the tags JSON column
// XClip keeps in sync through refresh_entry_tags_json).
func (s *Store) SetTags(id int64, tags []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM entry_tags WHERE entry_id=?`, id); err != nil {
		return err
	}
	for _, tag := range tags {
		if strings.TrimSpace(tag) == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO entry_tags (entry_id, tag) VALUES (?,?)`, id, tag); err != nil {
			return err
		}
	}
	// Millisecond precision, not strftime('%s','now')*1000: the sync cursor
	// advances to the cycle's start time in milliseconds, so a tag edit stamped
	// with the second it happened in fell BEFORE a cursor taken later in that
	// same second and was never pushed as a delta.
	if _, err := tx.Exec(`UPDATE clipboard_history SET tags=?, tags_updated_at=? WHERE id=?`,
		tagsJSON(tags), nowMillis(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// TrimTo deletes the oldest entries until at most `keep` remain, sparing the
// pinned and tagged ones (a user marked those as worth keeping). It returns
// the content of every row it deleted, so the caller can drop attachments no
// entry references any more. Called after every insert with the configured
// cap: the history otherwise grew without bound. Counting, choosing and
// deleting all happen in one transaction: with the count read outside it, an
// insert landing between the count and the deletes made the pass over-trim by
// that row.
func (s *Store) TrimTo(keep int) ([]string, error) {
	if keep <= 0 {
		return nil, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM clipboard_history`).Scan(&total); err != nil {
		return nil, err
	}
	if total <= keep {
		return nil, nil
	}
	rows, err := tx.Query(`SELECT id, content FROM clipboard_history
		WHERE is_pinned = 0 AND (tags = '' OR tags = '[]')
		ORDER BY sort_at ASC, id ASC LIMIT ?`, total-keep)
	if err != nil {
		return nil, err
	}
	var ids []int64
	var contents []string
	for rows.Next() {
		var id int64
		var content string
		if err := rows.Scan(&id, &content); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		contents = append(contents, content)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	removed := make([]string, 0, len(ids))
	for i, id := range ids {
		if err := deleteEntryTx(tx, id); err != nil {
			return removed, err
		}
		removed = append(removed, contents[i])
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return removed, nil
}

// TagEditsSince returns the entries whose tags were edited at or after the
// given time, oldest tag edit first. The sync cursor needs them: SetTags does
// not move sort_at, so a pure tag edit falls outside a time-window query and
// would otherwise wait for the next periodic snapshot to reach another device.
func (s *Store) TagEditsSince(since int64) ([]Entry, error) {
	if since <= 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT `+entryColumns+` FROM clipboard_history
		WHERE tags_updated_at >= ? ORDER BY tags_updated_at`, since)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, e)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	// The tags travel with the entry: the upload filters on them (a
	// sensitive-tagged entry must not sync, and the tag list itself is part of
	// the item), so an entry returned without them was uploaded as untagged.
	tagsByEntry, err := s.tagsForEntries(idsOf(out))
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Tags = tagsByEntry[out[i].ID]
	}
	return out, nil
}

// ListFilter narrows and pages the history list.
type ListFilter struct {
	Query       string // matched against preview and content (LIKE)
	ContentType string // exact type, empty = all
	Tag         string // entry must carry this tag, empty = any
	NoteOnly    bool   // only entries with a non-empty note
	Offset      int
	Limit       int
	// Since, when > 0, keeps only entries touched at or after that time:
	// sort_at when set, else created_at. The sync cursor uses it so the
	// incremental pull is filtered in SQL instead of fetching the whole
	// history (with its content and HTML columns) and discarding most of it.
	Since int64
}

// List returns one page of entries (pinned first, then by sort_at descending,
// id descending — XClip's list order) and the total match count.
func (s *Store) List(f ListFilter) ([]Entry, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.Query != "" {
		// Escape the LIKE wildcards: searching "100%" or "a_b" used to match
		// everything (% and _ are quantifiers, not literals).
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
		like := "%" + esc.Replace(f.Query) + "%"
		where = append(where, "(preview LIKE ? ESCAPE '\\' OR content LIKE ? ESCAPE '\\')")
		args = append(args, like, like)
	}
	if f.ContentType != "" {
		where = append(where, "content_type=?")
		args = append(args, f.ContentType)
	}
	if f.Tag != "" {
		where = append(where, "id IN (SELECT entry_id FROM entry_tags WHERE tag=?)")
		args = append(args, f.Tag)
	}
	if f.NoteOnly {
		where = append(where, "note <> ''")
	}
	if f.Since > 0 {
		where = append(where, "(CASE WHEN sort_at > 0 THEN sort_at ELSE created_at END) >= ?")
		args = append(args, f.Since)
	}
	clause := " WHERE " + strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM clipboard_history`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT ` + entryColumns + ` FROM clipboard_history` + clause +
		` ORDER BY is_pinned DESC,
			CASE WHEN is_pinned = 1 THEN pinned_order ELSE sort_at END DESC,
			sort_at DESC, id DESC
		LIMIT ? OFFSET ?`
	args = append(args, limit, f.Offset)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, e)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return nil, 0, rowsErr
	}
	// Attach tags for the whole page in ONE query (the history rows are
	// closed first: modernc/sqlite serves the next query only once the
	// previous result set is done), then group in Go.
	tagsByEntry, err := s.tagsForEntries(idsOf(out))
	if err != nil {
		return nil, 0, err
	}
	for i := range out {
		out[i].Tags = tagsByEntry[out[i].ID]
	}
	return out, total, rowsErr
}

func idsOf(entries []Entry) []int64 {
	ids := make([]int64, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	return ids
}

// tagsForEntries loads the tags of many entries, chunked: one IN list for a
// whole-history List exceeded SQLite's bound-parameter ceiling (32766 on the
// default build) and failed the page instead of returning it.
func (s *Store) tagsForEntries(ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	const chunk = 500
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		rows, err := s.db.Query(
			`SELECT entry_id, tag FROM entry_tags WHERE entry_id IN (`+placeholders+`) ORDER BY entry_id, tag`,
			anyArgs(batch)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var tag string
			if err := rows.Scan(&id, &tag); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = append(out[id], tag)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return nil, rowsErr
		}
	}
	return out, nil
}

func anyArgs(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func scanEntry(rows *sql.Rows) (Entry, error) {
	var e Entry
	var html, srcPath sql.NullString
	var pinned, hotkeyGlobal, groupGlobal, external int
	var tagsJSONCol string
	err := rows.Scan(
		&e.ID, &e.ContentType, &e.Content, &html, &e.SourceApp, &srcPath,
		&e.Timestamp, &e.Preview, &pinned, &e.ContentHash, &tagsJSONCol, &e.Note, &e.UseCount,
		&e.ItemHotkey, &hotkeyGlobal, &e.LastUsedAt, &e.CreatedAt, &e.SortAt,
		&e.MoveToGroupHotkey, &groupGlobal, &external, &e.PinnedOrder, &e.TagsUpdatedAt,
	)
	if err != nil {
		return Entry{}, err
	}
	if html.Valid {
		e.HTMLContent = &html.String
	}
	if srcPath.Valid {
		e.SourceAppPath = &srcPath.String
	}
	e.IsPinned = pinned != 0
	e.ItemHotkeyGlobal = hotkeyGlobal != 0
	e.MoveToGroupHotkeyGlobal = groupGlobal != 0
	e.IsExternal = external != 0
	return e, nil
}

func (s *Store) entryTags(id int64) ([]string, error) {
	rows, err := s.db.Query(`SELECT tag FROM entry_tags WHERE entry_id=? ORDER BY tag`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

func b(v bool) int {
	if v {
		return 1
	}
	return 0
}

// FindTextCandidates returns ids whose text-family content matches (hash or
// exact), newest first — clipboard_repo.rs find_text_candidates_with_conn.
func (s *Store) FindTextCandidates(content string) ([]int64, error) {
	hash := CalcTextHash(content)
	rows, err := s.db.Query(`
		SELECT id FROM clipboard_history
		WHERE content_type IN ('text','code','url','rich_text')
		  AND (content_hash = ? OR content = ?)
		ORDER BY sort_at DESC, id DESC`, hash, content)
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

// FindByContent returns one matching id for a non-text content type
// (clipboard_repo.rs find_by_content_with_conn); 0 when nothing matches. A
// query failure is an error, not "no match": the callers treat 0 as "insert a
// new entry", so a failed lookup duplicated an entry that was already there.
func (s *Store) FindByContent(content, contentType string) (int64, error) {
	if contentType == "image" {
		if hash, ok := ImageHashOf(content); ok {
			var id int64
			err := s.db.QueryRow(`
				SELECT id FROM clipboard_history
				WHERE (content_type = 'image' AND content_hash = ?) OR content = ?`, hash, content).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, nil
			}
			if err != nil {
				return 0, err
			}
			return id, nil
		}
	}
	hash := CalcTextHash(content)
	var id int64
	err := s.db.QueryRow(`
		SELECT id FROM clipboard_history
		WHERE (content_type = ? AND content_hash = ?) OR (content_type = ? AND content = ?)`,
		contentType, hash, contentType, content).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}
