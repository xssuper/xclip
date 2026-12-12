// Package uiapp is the application's windows: the main clipboard list, the
// settings panel, and the assembly that wires them to the services.
package uiapp

import (
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
	"xclip/internal/thumbs"
)

// PageSize is how many entries one page loads (XClip paginates the history).
const PageSize = 100

// typeFilter values, in UI order; "" is "all types".
var typeFilters = []string{"", "text", "code", "url", "rich_text", "image", "file", "video"}

// MainModel is everything the main window shows: the entry page, the search
// text, the type filter and the list state. The page function only reads it;
// actions mutate it and ask for a repaint.
type MainModel struct {
	Store *store.Store

	List   ui.ListState
	Search string
	Type   string

	// Entries is the loaded page (newest first). Total is the match count.
	Entries []store.Entry
	Total   int
	// Loaded says how many rows the list holds; StoreLoaded says how many of
	// them came from the store, which is the offset the next page asks for —
	// session entries sit above the store's rows and must not shift it.
	Loaded      int
	StoreLoaded int

	// MenuOpen is the row context menu's open state, MenuRow its row index.
	MenuOpen bool
	MenuRow  int

	// searchFocused says the search field has already been given the initial
	// focus (AutoFocus fires once, not on every paint — see mainpage.go).
	searchFocused bool

	// typeDirty says the type filter changed and the list must re-query at the
	// top of the next build (deferring it out of the click's declaration).
	typeDirty bool

	// WindowWide says the main window is wide enough for the two-column split
	// (TieZ's WIDE_LAYOUT_MIN_WIDTH = 550). The app sets it from the window's
	// frame; the split view shows only when it is wide, the setting is on and
	// there is something to show — a narrow window or an empty list gets the
	// full-width list instead of an empty detail pane beside it.
	WindowWide bool

	// Notify is set by the app to send system notifications (Task 9); the
	// model calls it after user actions, nil in tests.
	Notify func(title, body string)

	// OnChange is set by the app to repaint the window after a mutation.
	OnChange func()

	// Paste writes an entry back to the clipboard (Task 11's chain); the
	// model calls it on row activation. Nil in tests that only check UI.
	Paste func(e store.Entry) error

	// OpenSettings and OpenNote open the second windows; the app wires them.
	// Nil keeps the page testable without them.
	OpenSettings func()
	OpenNote     func(e store.Entry)

	// TagMenu declares the row's tag submenu (existing tags checked, a
	// toggle per tag, "manage tags" at the end); the app wires it to the
	// tag manager. Nil hides the submenu.
	TagMenu func(menu *ui.MenuItems, e store.Entry)

	// OpenEntry, RevealEntry and CopyToClipboard are the file-entry actions;
	// the app wires them. Nil hides the menu items.
	OpenEntry       func(e store.Entry)
	RevealEntry     func(e store.Entry)
	CopyToClipboard func(text string) error

	// HideAfterCopy hides the main window after an activation copy, so the
	// simulated Ctrl+V reaches the user's app instead of XClip (XClip's
	// copy-and-close flow). The app wires it to the window's Hide.
	HideAfterCopy func()

	// OnSelectionChanged follows the detail pane's selection (the app
	// watches a file entry's source for external-editor edits).
	OnSelectionChanged func(e store.Entry)

	// Unwatch releases a deleted entry's directory watch (the app wires it).
	Unwatch func(int64)

	// SessionEntries returns the in-memory session history (persistence off);
	// the app wires it to the pipeline. Nil in persistent mode.
	SessionEntries func() []*store.Entry
	// SessionUpdate and SessionDelete route a mutation to that history: a
	// session row's id is negative and the store has no row for it, so a plain
	// UPDATE/DELETE silently matched nothing (pin, delete, tags and notes did
	// not stick in session mode).
	SessionUpdate func(id int64, fn func(e store.Entry) store.Entry) bool
	SessionDelete func(id int64) bool

	// leadCache memoises RowLead bitmaps per entry id.
	leadCache map[int64]*ui.Bitmap

	// Settings drives the post-paste policies (AfterPaste) and the click
	// behaviour; the app keeps it loaded. Nil = defaults (no policies).
	Settings *Settings

	// SplitView shows the detail pane beside the list; Split is the divider
	// (its Pos defaults to a usable list width — a zero Pos collapses the pane).
	SplitView bool
	Split     ui.SplitterState

	// Detail is the right-hand pane's model (selected entry + actions).
	Detail DetailModel

	// searchChangedAt is when the search text last changed (UnixMilli). The page
	// re-queries only once the text has been still for searchDebounceMS, so
	// typing does not re-query the store on every keystroke.
	searchChangedAt int64
}

// Refresh re-queries the store for the current filter (first page).
func (m *MainModel) Refresh() {
	m.loadPage(0)
}

func (m *MainModel) loadPage(offset int) {
	filter := store.ListFilter{
		Query:       strings.TrimSpace(m.Search),
		ContentType: m.Type,
		Offset:      offset,
		Limit:       PageSize,
	}
	entries, total, err := m.Store.List(filter)
	if err != nil {
		return
	}
	storeRows := len(entries)
	// Session mode keeps its entries in memory only; prepend them (newest
	// first) on the FIRST page only. Prepending them on every page duplicated
	// them, and counting them in the next page's offset skipped the store rows
	// they had displaced.
	if offset == 0 && m.SessionEntries != nil {
		sess := m.SessionEntries()
		if len(sess) > 0 {
			query := strings.TrimSpace(m.Search)
			merged := make([]store.Entry, 0, len(sess)+len(entries))
			for i := len(sess) - 1; i >= 0; i-- {
				e := *sess[i]
				if m.Type != "" && e.ContentType != m.Type {
					continue
				}
				if query != "" && !strings.Contains(e.Preview, query) && !strings.Contains(e.Content, query) {
					continue
				}
				merged = append(merged, e)
			}
			entries = append(merged, entries...)
			total += len(merged)
		}
	}
	if offset == 0 {
		m.Entries = entries
		m.StoreLoaded = storeRows
	} else {
		m.Entries = append(m.Entries, entries...)
		m.StoreLoaded += storeRows
	}
	m.Loaded = len(m.Entries)
	m.Total = total
}

// LoadMore appends the next page when more rows exist.
func (m *MainModel) LoadMore() {
	if m.Loaded >= m.Total {
		return
	}
	m.loadPage(m.StoreLoaded)
}

// searchDebounceMS is how long the search text must be still before the list
// re-queries. 60ms is past the gap between keystrokes in a normal burst (so a
// burst is still one query) yet well under the ~100ms a pause reads as, so the
// result lands while the user is still thinking.
const searchDebounceMS = 60

// TouchSearch marks the search text dirty; the page calls it from the
// TextField binding's Changed().
func (m *MainModel) TouchSearch() { m.searchChangedAt = millisNow() }

// SearchSettled reports whether the search text has been still long enough to
// re-query, and clears the pending change.
func (m *MainModel) SearchSettled() bool {
	if m.searchChangedAt == 0 {
		return false
	}
	if millisNow()-m.searchChangedAt < searchDebounceMS {
		return false
	}
	m.searchChangedAt = 0
	return true
}

// ApplySearch re-queries now, ignoring the debounce.
func (m *MainModel) ApplySearch() {
	m.searchChangedAt = 0
	m.Refresh()
}

// sessionRow reports whether an id belongs to the in-memory session history:
// session ids are negative and the store has no row for them, so a plain
// UPDATE/DELETE matches nothing and the mutation must go through the hooks.
func (m *MainModel) sessionRow(id int64) bool {
	return id < 0 && (m.SessionUpdate != nil || m.SessionDelete != nil)
}

// SetPinned pins or unpins an entry, wherever it lives.
func (m *MainModel) SetPinned(e store.Entry, pinned bool, order int64) {
	if m.sessionRow(e.ID) && m.SessionUpdate != nil {
		m.SessionUpdate(e.ID, func(cur store.Entry) store.Entry {
			cur.IsPinned = pinned
			cur.PinnedOrder = order
			return cur
		})
		return
	}
	_ = m.Store.SetPinned(e.ID, pinned, order)
}

// SetNote writes an entry's remark, wherever it lives.
func (m *MainModel) SetNote(e store.Entry, note string) {
	if m.sessionRow(e.ID) && m.SessionUpdate != nil {
		m.SessionUpdate(e.ID, func(cur store.Entry) store.Entry {
			cur.Note = note
			return cur
		})
		return
	}
	_ = m.Store.SetNote(e.ID, note)
}

// SetTags replaces an entry's tags, wherever it lives.
func (m *MainModel) SetTags(e store.Entry, tags []string) {
	if m.sessionRow(e.ID) && m.SessionUpdate != nil {
		at := nowMillisUI()
		m.SessionUpdate(e.ID, func(cur store.Entry) store.Entry {
			cur.Tags = tags
			cur.TagsUpdatedAt = at
			return cur
		})
		return
	}
	_ = m.Store.SetTags(e.ID, tags)
}

// touchUse records a use without re-sorting (the sort order is
// MoveToTopAfterPaste's job).
func (m *MainModel) touchUse(e store.Entry, at int64) error {
	if m.sessionRow(e.ID) && m.SessionUpdate != nil {
		m.SessionUpdate(e.ID, func(cur store.Entry) store.Entry {
			cur.UseCount++
			cur.LastUsedAt = at
			return cur
		})
		return nil
	}
	return m.Store.TouchUse(e.ID, at)
}

// touchSortAt moves an entry to the top of the list without touching
// use_count.
func (m *MainModel) touchSortAt(e store.Entry, at int64) {
	if m.sessionRow(e.ID) && m.SessionUpdate != nil {
		m.SessionUpdate(e.ID, func(cur store.Entry) store.Entry {
			cur.SortAt = at
			return cur
		})
		return
	}
	_ = m.Store.TouchSortAt(e.ID, at)
}

// ClearHistory empties the history (pinned and tagged entries survive, as
// XClip's clear does) and reports how many went.
// ClearHistory empties the whole history (every page, not just the loaded
// one): pinned and tagged entries survive, as XClip's clear does. It returns
// how many went.
func (m *MainModel) ClearHistory() int {
	removed := 0
	// Session rows first: with persistence off the store list is empty, so
	// clearing it alone left the whole session history standing.
	if m.SessionEntries != nil && m.SessionDelete != nil {
		for _, se := range m.SessionEntries() {
			if se == nil || se.IsPinned || len(se.Tags) > 0 {
				continue
			}
			if m.SessionDelete(se.ID) {
				invalidateEntryThumbs(*se)
				m.InvalidateLead(se.ID)
				if m.Unwatch != nil {
					m.Unwatch(se.ID)
				}
				removed++
			}
		}
	}
	all, _, err := m.Store.List(store.ListFilter{Limit: 1 << 20})
	if err != nil {
		return removed
	}
	for _, e := range all {
		if e.IsPinned || len(e.Tags) > 0 {
			continue
		}
		if err := m.Store.Delete(e.ID); err == nil {
			invalidateEntryThumbs(e)
			m.InvalidateLead(e.ID)
			if m.Unwatch != nil {
				m.Unwatch(e.ID)
			}
			removed++
		}
	}
	m.Refresh()
	return removed
}

// CopyEntry puts an entry on the clipboard and records the use (XClip's
// paste-and-bump: the write-back happens first, then use_count/sort_at move).
func (m *MainModel) CopyEntry(e store.Entry) error {
	if m.Paste != nil {
		if err := m.Paste(e); err != nil {
			return err
		}
	}
	// The use is recorded WITHOUT re-sorting: moving the entry up the list
	// is MoveToTopAfterPaste's job (XClip's increment_use_count leaves
	// sort_at alone; the review's important #3).
	return m.touchUse(e, time.Now().UnixMilli())
}

// TogglePin pins or unpins an entry.
func (m *MainModel) TogglePin(e store.Entry) {
	order := int64(0)
	if !e.IsPinned {
		order = time.Now().UnixMilli()
	}
	m.SetPinned(e, !e.IsPinned, order)
	m.Refresh()
}

// DeleteEntry removes one entry.
func (m *MainModel) DeleteEntry(e store.Entry) {
	if m.sessionRow(e.ID) && m.SessionDelete != nil {
		m.SessionDelete(e.ID)
	} else {
		_ = m.Store.Delete(e.ID)
	}
	// The review's important #9: the thumbnail cache outlived its
	// source (RemoveCached had no production caller). The memoised row bitmap
	// and the directory watch outlive it too.
	invalidateEntryThumbs(e)
	m.InvalidateLead(e.ID)
	if m.Unwatch != nil {
		m.Unwatch(e.ID)
	}
	m.Refresh()
}

// invalidateEntryThumbs drops the thumbnail cache for an entry's
// attachment (images and files carry their path in Content).
func invalidateEntryThumbs(e store.Entry) {
	if e.ContentType != "image" && e.ContentType != "file" && e.ContentType != "video" {
		return
	}
	for _, path := range strings.Split(e.Content, "\n") {
		if t := strings.TrimSpace(path); t != "" {
			thumbs.RemoveCached(t)
		}
	}
}

// EntryAt returns the entry at a list row, or false.
func (m *MainModel) EntryAt(row int) (store.Entry, bool) {
	if row < 0 || row >= len(m.Entries) {
		return store.Entry{}, false
	}
	return m.Entries[row], true
}

// TimeLabel renders an entry's timestamp the way XClip does: today as
// HH:MM, yesterday as i18n "yesterday", older as a date.
func (m *MainModel) TimeLabel(e store.Entry) string {
	ts := time.UnixMilli(e.SortAt)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if ts.After(today) {
		// Seconds matter for a clipboard: two copies minutes apart are
		// different records, and "15:04" twice in a row reads like a duplicate.
		return ts.Format("15:04:05")
	}
	yesterday := today.AddDate(0, 0, -1)
	if ts.After(yesterday) {
		return i18n.T("ft_yesterday")
	}
	return ts.Format("2006-01-02")
}

// TypeLabel renders a content type's filter label.
func TypeLabel(t string) string {
	switch t {
	case "":
		return i18n.T("all_types")
	case "text":
		return i18n.T("type_text")
	case "code":
		return i18n.T("type_code")
	case "url":
		return i18n.T("type_url")
	case "rich_text":
		return i18n.T("type_rich_text")
	case "image":
		return i18n.T("type_image")
	case "file":
		return i18n.T("type_file")
	case "video":
		return i18n.T("type_video")
	}
	return t
}

// TypeChoices is the Select's option list (labels via TypeLabel).
func TypeChoices() []string { return append([]string{}, typeFilters...) }

// millisNow is time.Now().UnixMilli, split out so tests can freeze it.
var millisNow = func() int64 { return time.Now().UnixMilli() }

// InvalidateLead drops one entry's memoised row bitmap, so the next paint
// re-decodes it. An external editor's save must call this: RowLead caches per
// entry id and would otherwise keep returning the pre-edit picture even after
// the thumbnail cache was cleared.
func (m *MainModel) InvalidateLead(id int64) {
	if m.leadCache != nil {
		delete(m.leadCache, id)
	}
}

// RowLead returns the row's leading picture: an image thumbnail for image
// entries, the file icon for file/video entries, nil otherwise (or on failure
// — the row falls back to its text). Results are cached by the thumbs package;
// the model memoises per entry id so a repaint does not re-decode.
func (m *MainModel) RowLead(e store.Entry) *ui.Bitmap {
	// Initialise the cache once for every branch: the file/video path used to
	// write to it without a nil check, so a list whose first lead-bearing entry
	// was a file or video panicked on "assignment to entry in nil map" (the
	// installed release build hit this on first paint; the dev data happened to
	// render an image first, which initialises the map).
	if m.leadCache == nil {
		m.leadCache = map[int64]*ui.Bitmap{}
	}
	switch e.ContentType {
	case "image":
		if e.Content == "" || strings.HasPrefix(e.Content, "data:") {
			return nil
		}
		if bm, ok := m.leadCache[e.ID]; ok {
			return bm
		}
		bm, err := thumbs.Thumbnail(e.Content, thumbs.MaxSide)
		if err != nil {
			return nil
		}
		m.leadCache[e.ID] = &bm
		return &bm
	case "file", "video":
		if e.Content == "" {
			return nil
		}
		if bm, ok := m.leadCache[e.ID]; ok {
			return bm
		}
		path := strings.SplitN(e.Content, "\n", 2)[0]
		bm, err := app.FileIcon(path, 32)
		if err != nil {
			return nil
		}
		m.leadCache[e.ID] = &bm
		return &bm
	}
	return nil
}

// AfterPaste applies the post-paste policies to an entry the user just
// pasted (XClip's delete_after_paste / move_to_top_after_paste):
//   - ClickCopyOnly is handled by the caller (no simulated keystroke);
//   - DeleteAfterPaste removes plain (unpinned, untagged) entries;
//   - MoveToTopAfterPaste moves the entry above the rest (sort_at = now).
func (m *MainModel) AfterPaste(e store.Entry) {
	st := m.Settings
	if st == nil {
		return
	}
	if st.MoveToTopAfterPaste {
		// Re-sort only: the use was already counted by the copy path
		// (TouchUse), so this must not increment use_count again.
		m.touchSortAt(e, nowMillisUI())
	}
	if st.DeleteAfterPaste && !e.IsPinned && len(e.Tags) == 0 {
		// Through DeleteEntry: a bare Store.Delete left the thumbnail cache,
		// the memoised row bitmap and the directory watch behind.
		m.DeleteEntry(e)
	} else {
		m.Refresh()
	}
	if m.OnChange != nil {
		m.OnChange()
	}
}

func nowMillisUI() int64 { return time.Now().UnixMilli() }
