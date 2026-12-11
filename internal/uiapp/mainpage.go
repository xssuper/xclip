package uiapp

import (
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
	"xclip/internal/thumbs"
)

// Page declares the main window: a search bar with a type filter and the
// clear-history button on top, the virtualised entry list filling the middle,
// and the clear-confirm dialog over it. It reads MainModel; the clicks handled
// where their controls are declared are the only mutations.
func (m *MainModel) Page(c ui.C) {
	theme := *c.Theme()

	// A type-filter change re-queries here, at the top of the build, rather than
	// from the button's click: a Refresh during declaration left the frame in a
	// state the click's repaint re-entered after layout (the "declared after the
	// page was laid out" panic).
	if m.typeDirty {
		m.typeDirty = false
		m.Refresh()
	}

	// Search debounce: re-query once the search text has been still for
	// searchDebounceMS, so a burst of keystrokes is a single store query. While
	// the text is still changing, ask for a paint after the remaining delay so
	// the query fires when typing pauses (a frame that does not ask leaves the
	// app idle, so this must be repeated each frame).
	if m.searchChangedAt != 0 {
		if m.SearchSettled() {
			m.Refresh()
		} else if canvas := c.Canvas(); canvas != nil {
			left := time.Duration(searchDebounceMS-int64(millisNow()-m.searchChangedAt)) * time.Millisecond
			if left < 0 {
				left = 0
			}
			canvas.RequestFrameIn(left)
		}
	}
	// Enter / double-click activation from the previous paint.
	m.handleSubmitted()
	// Selection sync: the detail pane follows the list's choice.
	m.syncSelection()

	// Top bar: the search field with the history actions beside it.
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		search := ui.TextField(c, &m.Search, "", typeSearchPlaceholder()).Grow(1)
		// Put the cursor in the search field when the window opens, so the first
		// thing typed lands in it. AutoFocus asks for the focus on every paint,
		// and each request settles into a retry that re-declares the page after
		// layout — the "declared after the page was laid out" panic. Ask once:
		// the flag is set after the first paint, so the focus lands and stays
		// without re-triggering the settle on later paints.
		if !m.searchFocused {
			m.searchFocused = true
			search = search.AutoFocus()
		}
		if search.Changed() {
			m.TouchSearch()
		}
		// Clear the search box, shown only while there is something to clear so
		// the toolbar does not carry a dead button on an empty search.
		if m.Search != "" {
			if iconAction(c, iconClearSearch, i18nT("clear_search"), theme.MutedForeground, theme.Foreground) {
				m.Search = ""
				m.ApplySearch()
			}
		}
		// Clear-history moved to the settings data group: a destructive action
		// does not belong beside the search box.
		//
		// Open the settings window after this paint, not in it: OpenWindow
		// creates a native window, whose message loop repaints this window
		// while the declaration is still running. That nested paint re-runs
		// this click (Clicked stays true for the pass), so one click opened two
		// settings windows, and it ended the outer frame — the "declared after
		// the page was laid out" fault. AfterPaint defers the window to the end
		// of the event pass, outside any paint.
		if ui.Button(c, i18nT("settings")).Ghost().Clicked() && m.OpenSettings != nil {
			c.After(m.OpenSettings)
		}
	})
	// The category tabs under the search box (TieZ's layout): 全部 plus one tab
	// per content type. Clicking a tab re-queries the list.
	//
	// Hand-rolled as a row of buttons rather than ui.Tabs: base.Tabs declares an
	// element after the page was laid out on the click's repaint (the frame is
	// already done), which panics. A row of Ghost buttons that light up when
	// selected gives the same tabs without that timing.
	typeChoices := TypeChoices()
	ui.Row(c).FillWidth().Gap(4).Items(ui.Center).Children(func() {
		for _, choice := range typeChoices {
			selected := choice == m.Type
			btn := ui.Button(c, TypeLabel(choice))
			if selected {
				btn = btn.Outline()
			} else {
				btn = btn.Ghost()
			}
			if btn.Clicked() && m.Type != choice {
				m.Type = choice
				m.typeDirty = true
			}
		}
	})

	// The list takes the room left over; an empty list shows the empty state.
	// With the split view on, the detail pane sits beside it.
	// The split view is conditional, as TieZ's is: the setting on, the window
	// wide enough (>= 550), and something to show. Otherwise the list takes the
	// whole window — no empty detail pane beside it.
	splitActive := m.SplitView && m.WindowWide && len(m.Entries) > 0

	ui.Row(c).Fill().Grow(1).Children(func() {
		// Split view: the list column takes the splitter's chosen width
		// (default 420 when unset); the detail column takes the rest.
		listWidth := float32(0)
		if splitActive {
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
			// AlwaysScrollbars keeps the list's scrollbar drawn at rest (a gutter
			// while the content overflows) instead of the hover-only overlay that
			// fades away — the list is the window's main content and should show
			// that it scrolls.
			ui.List(c, &m.List, len(m.Entries), func(row ui.ListRow) {
				m.row(row, theme)
			}).Label(i18nT("search")).Grow(1).AlwaysScrollbars()
			if len(m.Entries) == 0 {
				ui.Column(c).Fill().Items(ui.Center).Children(func() {
					ui.Text(c, i18nT("no_items")).FontSize(15).Muted()
				})
			}
		})
		if splitActive {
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

}

// row is one entry as a card (the layout TieZ's list uses): a header line with
// the source app and the time, the content preview beneath it, and per-row
// action icons (copy, pin, delete) on the right. A click chooses; Enter or
// double-click copies; the context menu carries the rest (note, tags, file
// actions). The source line is what makes the list read as a history of where
// each copy came from rather than a wall of text.
func (m *MainModel) row(row ui.ListRow, theme ui.Theme) {
	e, ok := m.EntryAt(row.Index)
	if !ok {
		return
	}
	c := row.C
	row.Element.Pad(8).PadX(14).Gap(10).Items(ui.Center).Hover(ui.Look{}.Background(theme.Hover))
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
	// An image's stored preview is the placeholder "[Image Content]"; show the
	// file's name (or a neutral label) instead so the row says what was copied.
	if e.ContentType == "image" && (preview == "[Image Content]" || preview == "") {
		preview = imageLabel(e)
	}
	source := e.SourceApp
	if source == "" {
		source = i18nT("source_unknown")
	}
	row.Element.Children(func() {
		// The row's Element is a Row: a Divider declared with its C paints
		// vertical (1px wide) at the row's end, not a hairline between rows.
		// Wrap the content in a Column so the hairline under it is horizontal
		// and spans the row — a dense list of near-identical rows otherwise
		// reads as one blob.
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			// Header: source app + type tag on the left, time on the right.
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				// The source name is capped so a long process name cannot push the
				// type tag and time out of the row; the time keeps a fixed width
				// (Grow(1) let the icon column clip it).
				ui.Text(c, source).Muted().FontSize(11).Ellipsis().MaxWidth(150)
				ui.Text(c, TypeLabel(e.ContentType)).Muted().FontSize(11)
				ui.Text(c, m.TimeLabel(e)).Muted().FontSize(11).Width(86)
			})
			// Content: the preview, ellipsised to one line. A picture (or file /
			// video) entry leads its content with a real thumbnail at a viewable
			// size — the header's 16px lead was too small to tell anything apart.
			// Resting the pointer on the thumbnail opens a popover with the large
			// picture, so the row stays compact but the capture is still legible.
			if lead := m.RowLead(e); lead != nil && (e.ContentType == "image" || e.ContentType == "file" || e.ContentType == "video") {
				// ui.ID(c) names this element uniquely within the page, so the
				// hover check below matches this row's thumbnail and no other.
				thumbID := ui.ID(c)
				hover := false
				ui.Row(c).Gap(10).Items(ui.Center).Children(func() {
					// The thumbnail sits in a Hit-bearing container: an image
					// element's own Hit does not register a pointer target, so the
					// container (which does) carries the identity and the tooltip.
					thumbBox := ui.Row(c).Shrink(0).Hit(thumbID, preview)
					thumbBox.Children(func() {
						// Fit the thumbnail inside rowThumbSide square, keeping the
						// picture's aspect ratio — a square Size would stretch a
						// wide or tall capture out of shape.
						tw, th := thumbs.FitWithin(lead.Width, lead.Height, rowThumbSide)
						ui.Image(c, *lead).Size(float32(tw), float32(th))
					})
					// The thumbnail's hit sits over the row's, so a click on it
					// would not reach the row and the row would not select. Select
					// the row here so clicking the picture chooses it, as clicking
					// the rest of the row does.
					if c.Canvas().Clicked(thumbID) {
						m.List.Select(row.Index)
						m.syncSelection()
					}
					hover = c.Canvas().Hovered() == thumbID
					if hover {
						open := true
						popW, _ := thumbs.FitWithin(lead.Width, lead.Height, rowPreviewSide)
						ui.Popover(c, thumbBox, &open, ui.PopoverSpec{
							Width:     float32(popW) + 24,
							Side:      ui.PopoverTop,
							NoDismiss: true,
							Instant:   true,
						}, func() {
							// The large picture likewise keeps its aspect ratio.
							pw, ph := thumbs.FitWithin(lead.Width, lead.Height, rowPreviewSide)
							ui.Image(c, *lead).Size(float32(pw), float32(ph))
						})
					}
					ui.Text(c, preview).Ellipsis().FontSize(13).Grow(1)
				})
			} else {
				ui.Text(c, preview).Ellipsis().FontSize(13)
			}
		})
		// Per-row actions: copy, pin, delete — Lucide vector glyphs (not emoji,
		// which render as clashing coloured blobs). Each icon is a Hit so it is
		// clickable and carries the tooltip naming the action; the muted tint
		// keeps them quiet until the pointer reaches for one.
		//
		// Shrink(0): a row whose preview is longer than the flexible text can
		// squeeze hands its shortage to this row too, crushing the three 26px
		// boxes into a few pixels apiece — the icons overlapped into one blob
		// on exactly the rows with long content. The action group keeps its
		// width; the preview text ellipsises instead.
		ui.Row(c).Gap(2).Items(ui.Center).Shrink(0).Children(func() {
			if iconAction(c, iconCopy, i18nT("copy"), theme.MutedForeground, theme.Foreground) {
				_ = m.CopyEntry(e)
				if m.Notify != nil {
					m.Notify(i18nT("app_name"), i18nT("copied_to_clipboard"))
				}
				if m.OnChange != nil {
					m.OnChange()
				}
			}
			pinLabel, pinTint, pinHot := i18nT("pin"), theme.MutedForeground, theme.Foreground
			if e.IsPinned {
				// The pinned state lives on the icon itself (an amber pin),
				// not in a second 📌 next to the time.
				pinLabel = i18nT("unpin")
				pinTint, pinHot = theme.Warning, theme.Warning
			}
			if iconAction(c, iconPin, pinLabel, pinTint, pinHot) {
				m.TogglePin(e)
				if m.OnChange != nil {
					m.OnChange()
				}
			}
			if iconAction(c, iconTrash, i18nT("delete"), theme.MutedForeground, theme.Danger) {
				m.DeleteEntry(e)
				if m.OnChange != nil {
					m.OnChange()
				}
			}
		})
		if row.Index < len(m.Entries)-1 {
			ui.Divider(c)
		}
	})

	// Right-click menu: tags, note, sticker, open and reveal live in the detail
	// pane, which only renders when the split view is on — with it off (the
	// default) those actions were unreachable from the list. MenuOpen/MenuRow/
	// OpenNote/TagMenu existed for exactly this menu and nothing declared it.
	if m.TagMenu != nil || m.OpenNote != nil {
		ui.ContextMenu(c, row.Element, func(menu *ui.MenuItems) {
			if m.OpenNote != nil && menu.Item(i18nT("edit_note")).Clicked() {
				m.OpenNote(e)
			}
			if m.TagMenu != nil {
				m.TagMenu(menu, e)
			}
		})
	}
}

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

// iconAction paints one row action glyph (a Lucide vector icon) as a clickable,
// tooltip-bearing control, and reports whether it was clicked this frame. tint
// is the glyph at rest, hot the tint while the pointer is on it, so the actions
// stay quiet until reached for (and delete can warm to the danger colour).
func iconAction(c ui.C, icon gfx.Icon, tooltip string, tint, hot gfx.Color) bool {
	// Wrap the glyph in a fixed 26px box so the three icons share one baseline
	// and one spacing: their paths sit at different heights inside the 24-unit
	// viewBox (copy's sheet is high, trash's lid low), and drawing them bare
	// lets those offsets show as a ragged row. The wrapper is the hit target
	// and carries the tooltip; the glyph itself stays non-interactive.
	id := ui.ID(c)
	wrapper := ui.Column(c).Size(26, 26).Items(ui.Center).Justify(ui.Center).Shrink(0)
	wrapper = wrapper.Hit(id, tooltip).Tooltip(tooltip)
	clicked := wrapper.Clicked()
	color := tint
	if clicked || c.Canvas().Hovered() == id {
		color = hot
	}
	wrapper.Children(func() {
		ui.Icon(c, icon).Size(18, 18).Color(color)
	})
	return clicked
}

// rowThumbSide is the edge of a picture/file/video row's content thumbnail —
// big enough to tell one capture from another at a glance.
const rowThumbSide = 56

// rowPreviewSide is the edge of the large picture a hover popover shows over a
// row's thumbnail: the capture at a size worth reading. The longest edge is
// capped at this; the other follows the picture's aspect ratio.
const rowPreviewSide = 360

// imageLabel names an image entry for its row's content line: the attachment's
// file name when there is one, else a neutral "图片" so the row is not a bare
// placeholder.
func imageLabel(e store.Entry) string {
	if e.Content == "" {
		return i18nT("type_image")
	}
	base := e.Content
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	if base == "" {
		return i18nT("type_image")
	}
	return base
}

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
