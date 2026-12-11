package uiapp

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

// Page declares the main window: a search bar with a type filter and the
// clear-history button on top, the virtualised entry list filling the middle,
// and the clear-confirm dialog over it. It reads MainModel; the clicks handled
// where their controls are declared are the only mutations.
func (m *MainModel) Page(c ui.C) {
	theme := *c.Theme()

	// Search debounce: a changed search re-queries on the next paint.
	if m.searchDebounce > 0 {
		m.ApplySearch()
	}
	// Enter / double-click activation from the previous paint.
	m.handleSubmitted()
	// Selection sync: the detail pane follows the list's choice.
	m.syncSelection()

	// Top bar.
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		search := ui.TextField(c, &m.Search, "", typeSearchPlaceholder()).Grow(1)
		if search.Changed() {
			m.TouchSearch()
		}
		choices := TypeChoices()
		filter := ui.Select(c, &m.Type, choices, TypeLabel)
		if _, ok := filter.Picked(); ok {
			m.Refresh()
		}
		if ui.Button(c, i18nT("clear_history")).Outline().Clicked() {
			m.ConfirmClear = true
		}
		if ui.Button(c, i18nT("settings")).Ghost().Clicked() && m.OpenSettings != nil {
			m.OpenSettings()
		}
	})

	// The list takes the room left over; an empty list shows the empty state.
	// With the split view on, the detail pane sits beside it.
	ui.Row(c).Fill().Grow(1).Children(func() {
		// Split view: the list column takes the splitter's chosen width
		// (default 420 when unset); the detail column takes the rest.
		listWidth := float32(0)
		if m.SplitView {
			listWidth = m.Split.Pos
			if listWidth <= 0 {
				listWidth = 420
			}
		}
		// One column, sized once: declaring a Grow column and then a Width column
		// declares TWO siblings in the Row, and the leftover Grow column leaves a
		// dead gutter beside the list (the ~166px empty strip). Pick the size
		// before declaring.
		listCol := ui.Column(c)
		if listWidth > 0 {
			listCol.Width(listWidth)
		} else {
			listCol.Grow(1)
		}
		listCol.Children(func() {
			ui.List(c, &m.List, len(m.Entries), func(row ui.ListRow) {
				m.row(row, theme)
			}).Label(i18nT("search")).Grow(1)
			if len(m.Entries) == 0 {
				ui.Column(c).Fill().Items(ui.Center).Children(func() {
					ui.Text(c, i18nT("no_items")).FontSize(15).Muted()
				})
			}
		})
		if m.SplitView {
			ui.Splitter(c, &m.Split).Mins(280, 240).Label(i18nT("detail_pane"))
			ui.Column(c).Grow(1).Children(func() {
				m.Detail.DetailPane(c)
			})
		}
	})

	// Pagination footer: a "load more" button while pages remain.
	if m.Loaded < m.Total {
		ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
			if ui.Button(c, i18nT("load_more")).Ghost().Clicked() {
				m.LoadMore()
				if m.OnChange != nil {
					m.OnChange()
				}
			}
		})
	}

	// Clear-history confirmation.
	ui.Modal(c, &m.ConfirmClear, i18nT("clear_confirm_title"), ui.ModalSpec{}, func() {
		ui.Paragraph(c, i18nT("clear_confirm_message"), 3)
	}, func() {
		if ui.Button(c, i18nT("cancel")).Ghost().Clicked() {
			m.ConfirmClear = false
		}
		if ui.Button(c, i18nT("clear_confirm_action")).Destructive().Clicked() {
			m.ConfirmClear = false
			removed := m.ClearHistory()
			if m.Notify != nil && removed > 0 {
				m.Notify(i18nT("clear_history"), itoa(removed))
			}
			if m.OnChange != nil {
				m.OnChange()
			}
		}
	})
}

// row is one entry: preview text, type and time on the left, a pin marker and
// the row's context menu on the right. A click chooses; Enter/double-click
// copies; the context menu carries pin/delete/note.
func (m *MainModel) row(row ui.ListRow, theme ui.Theme) {
	e, ok := m.EntryAt(row.Index)
	if !ok {
		return
	}
	c := row.C
	row.Element.Pad(8).PadX(14).Gap(8).Items(ui.Center).Hover(ui.Look{}.Background(theme.Hover))
	if row.Current() {
		// The selected row: the selection colour fills it, so the detail pane's
		// subject is obvious in the list (viva's Border is all-sides; a left
		// accent would need a container, which the row's Element is not).
		row.Element.Background(theme.Selection)
	}

	preview := e.Preview
	if preview == "" {
		preview = typeName(e.ContentType)
	}
	row.Element.Children(func() {
		// The row's Element is a Row: a Divider declared with its C paints
		// vertical (1px wide) at the row's end, not a hairline between rows.
		// Wrap the content in a Column so the hairline under it is horizontal
		// and spans the row — a dense list of near-identical rows otherwise
		// reads as one blob.
		ui.Column(c).Grow(1).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if lead := m.RowLead(e); lead != nil {
					ui.Image(c, *lead)
				}
				ui.Text(c, preview).Ellipsis().Grow(1)
				// The type tag and the time keep their widths: a long preview
				// otherwise squeezes them (the tag clipped to one glyph).
				ui.Text(c, TypeLabel(e.ContentType)).Muted().FontSize(11).Width(44)
				// A fixed-width time column: the widest form is a full date
				// (2006-01-02), and without a reserved width it clips against the
				// divider on the rows that fall outside today/yesterday.
				ui.Text(c, m.TimeLabel(e)).Muted().FontSize(11).Width(86)
				if e.IsPinned {
					// The pin marker is icon-only; Text is an identity-less
					// leaf, so the tooltip lives on a Row given an identity.
					ui.Row(c).Hit(ui.ID(c), i18nT("pinned")).
						Tooltip(i18nT("pinned")).Children(func() {
						ui.Text(c, "📌")
					})

				}
			})
			if row.Index < len(m.Entries)-1 {
				ui.Divider(c)
			}
		})
	})

	// Context menu: copy, pin toggle, tags, note, delete. The menu body runs
	// while the menu is open, inside the paint that declared it; viva vet
	// flags any C kept in a closure, so the open functions go through the
	// model instead.
	ui.ContextMenu(c, row.Element, func(menu *ui.MenuItems) {
		if menu.Item(i18nT("copy")).Clicked() {
			m.activate(row.Index)
		}
		if menu.Item(pinLabel(e.IsPinned)).Clicked() {
			m.TogglePin(e)
			notifyPin(m, e)
		}
		if m.TagMenu != nil {
			menu.Sub(i18nT("tags"), func(sub *ui.MenuItems) {
				m.TagMenu(sub, e)
			})
		}
		if isFileEntry(e) {
			if menu.Item(i18nT("open_file_location")).Clicked() && m.OpenEntry != nil {
				m.OpenEntry(e)
			}
			if menu.Item(i18nT("reveal_in_folder")).Clicked() && m.RevealEntry != nil {
				m.RevealEntry(e)
			}
			if menu.Item(i18nT("copy_path")).Clicked() {
				copyEntryPath(m, e)
			}
		}
		if menu.Item(i18nT("edit_note")).Clicked() && m.OpenNote != nil {
			m.OpenNote(e)
		}
		if menu.Item(i18nT("delete")).Destructive().Clicked() {
			m.DeleteEntry(e)
		}
	})
}

// handleSubmitted runs after the paint: Enter or a double click on a row
// copies that entry.
func (m *MainModel) handleSubmitted() {
	if row, ok := m.List.Submitted(); ok {
		m.activate(row)
	}
}

// activate copies an entry to the clipboard, records the use, applies the
// post-paste policies (delete / move-to-top — XClip's handle_post_paste_actions
// runs on EVERY click paste, the review's important #3), then hides the
// window so a simulated paste reaches the user's app.
func (m *MainModel) activate(index int) {
	e, ok := m.EntryAt(index)
	if !ok {
		return
	}
	if err := m.CopyEntry(e); err == nil {
		if m.Notify != nil {
			m.Notify(i18nT("app_name"), i18nT("copied_to_clipboard"))
		}
		m.AfterPaste(e)
	}
	m.Refresh()
	if m.OnChange != nil {
		m.OnChange()
	}
	if m.HideAfterCopy != nil {
		m.HideAfterCopy()
	}
}

func pinLabel(pinned bool) string {
	if pinned {
		return i18nT("unpin")
	}
	return i18nT("pin")
}

func notifyPin(m *MainModel, e store.Entry) {
	if m.Notify == nil {
		return
	}
	if e.IsPinned {
		m.Notify(i18nT("app_name"), i18nT("pinned"))
	} else {
		m.Notify(i18nT("app_name"), i18nT("unpin"))
	}
}

func typeName(t string) string {
	if t == "" {
		return ""
	}
	return TypeLabel(t)
}

// i18nT is i18n.T under a shorter name the page uses constantly.
func i18nT(key string) string { return i18n.T(key) }

func itoa(n int) string { return strconv.Itoa(n) }

func typeSearchPlaceholder() string { return i18n.T("search_placeholder") }

// isFileEntry reports whether an entry's content is a path (file ops apply).
func isFileEntry(e store.Entry) bool {
	switch e.ContentType {
	case "file", "video", "image":
		return e.Content != "" && !strings.HasPrefix(e.Content, "data:")
	}
	return false
}

func copyEntryPath(m *MainModel, e store.Entry) {
	path := strings.SplitN(e.Content, "\n", 2)[0]
	if m.CopyToClipboard != nil {
		_ = m.CopyToClipboard(path)
	}
}

// syncSelection mirrors the list's chosen row into the detail model. A list
// without a choice yet (Selected() == -1, before any click) keeps whatever
// the app seeded — the pane shows the first entry or nothing by its own rule.
func (m *MainModel) syncSelection() {
	if !m.SplitView {
		return
	}
	// Arrow-key selection off: the pane does not follow the list's
	// choice (the review's important #8 — the switch was decorative).
	if m.Settings != nil && !m.Settings.ArrowKeySelection {
		return
	}
	row := m.List.Selected()
	if row < 0 {
		return
	}
	if row >= len(m.Entries) {
		m.Detail.Selected = nil
		return
	}
	e := m.Entries[row]
	m.Detail.Selected = &e
	// The app follows a file entry's source file (external-editor
	// sync-back, the review's important #10).
	if m.OnSelectionChanged != nil {
		m.OnSelectionChanged(e)
	}
	// Seed the note draft when the selection changes.
	if m.Detail.noteID != e.ID {
		m.Detail.NoteDraft = e.Note
		m.Detail.TagInput = ""
		m.Detail.noteID = e.ID
	}
}
