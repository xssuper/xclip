package uiapp

import (
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/vivaui/viva/app"
	"xclip/internal/clipops"
	"xclip/internal/i18n"
	"xclip/internal/store"

	"xclip/internal/thumbs"
)

// DetailModel is the main window's right-hand detail pane: the selected
// entry's full content (text, image thumbnail, text-file preview, rich-text
// decision), its note and tags, and the action row (copy/pin/delete/open/
// reveal). Ported from XClip's ClipboardDetailPane.tsx minus the AI actions
// (cut from scope).
type DetailModel struct {
	// Selected is the entry the pane shows; nil when none.
	Selected *store.Entry
	// Store reads notes/tags/files.
	Store *store.Store
	// Actions the app wires (all optional; nil hides the button).
	Copy      func(e store.Entry)
	TogglePin func(e store.Entry)
	Delete    func(e store.Entry)
	Open      func(e store.Entry)
	Reveal    func(e store.Entry)
	SaveNote  func(e store.Entry, note string)
	SetTags   func(e store.Entry, tags []string)
	// Sticker pins an image entry to the desktop (P5; the app wires it to
	// openSticker); nil hides the button.
	Sticker func(e store.Entry)
	// NoteDraft is the note being edited.
	NoteDraft string
	// TagInput is the tag being added.
	TagInput string

	// noteID tracks which entry's note is being edited (draft seeding).
	noteID int64
}

// DetailPane renders the pane's content into c (called inside the main page's
// right column).
func (d *DetailModel) DetailPane(c ui.C) {
	e := d.Selected
	if e == nil {
		ui.Column(c).Fill().Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("detail_empty")).Muted()
		})
		return
	}
	ui.Column(c).Fill().Pad(16).Gap(10).Children(func() {
		// Header: type + time + actions. Copy is the pane's primary action and
		// renders filled; pin and delete stay secondary. A divider separates
		// the header from the content so the pane reads as header over body.
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, TypeLabel(e.ContentType)).Bold()
			ui.Text(c, timeLabelFor(*e)).Muted().Grow(1)
			if d.Copy != nil && ui.Button(c, i18n.T("copy")).Clicked() {
				d.Copy(*e)
			}
			if d.TogglePin != nil {
				label := i18n.T("pin")
				if e.IsPinned {
					label = i18n.T("unpin")
				}
				if ui.Button(c, label).Ghost().Clicked() {
					d.TogglePin(*e)
				}
			}
			if d.Delete != nil && ui.Button(c, i18n.T("delete")).Ghost().Destructive().Clicked() {
				d.Delete(*e)
			}
			// The sticker is its own native window: opening it here would
			// pump messages and repaint this page mid-declaration. Defer it
			// to AfterPaint like the settings and about windows.
			if d.Sticker != nil && e.ContentType == "image" &&
				ui.Button(c, i18n.T("pin_sticker")).Ghost().Tooltip(i18n.T("pin_sticker_desc")).Clicked() {
				entry := *e
				c.After(func() { d.Sticker(entry) })
			}
		})
		ui.Divider(c)

		// Content.
		d.contentPane(c, *e)

		// Tags.
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			for _, tag := range e.Tags {
				// The review's minor #16: the chip was display-only; a
				// press removes the tag.
				if tagChip(c, tag) && d.SetTags != nil {
					var kept []string
					for _, t := range e.Tags {
						if t != tag {
							kept = append(kept, t)
						}
					}
					d.SetTags(*e, kept)
				}
			}
			if d.SetTags != nil {
				input := ui.TextField(c, &d.TagInput, "", i18n.T("add_tag")).Grow(1)
				_ = input
				if ui.Button(c, i18n.T("add_tag")).Ghost().Clicked() {
					if t := strings.TrimSpace(d.TagInput); t != "" {
						// Deduplicate before appending (the review's minor
						// #16: the in-memory slice showed the tag twice).
						dup := false
						for _, existing := range e.Tags {
							if existing == t {
								dup = true
							}
						}
						if !dup {
							tags := append(append([]string{}, e.Tags...), t)
							d.SetTags(*e, tags)
						}
						d.TagInput = ""
					}
				}
			}
		})

		// Note.
		if d.SaveNote != nil {
			ui.Text(c, i18n.T("detail_note")).Muted()
			ui.TextArea(c, &d.NoteDraft, "", i18n.T("note_placeholder")).Grow(1)
			if ui.Button(c, i18n.T("confirm")).Clicked() {
				d.SaveNote(*e, d.NoteDraft)
			}
		}
	})
}

// contentPane shows the entry's content by type.
func (d *DetailModel) contentPane(c ui.C, e store.Entry) {
	switch e.ContentType {
	case "image":
		if bm := thumbnailFor(c, e); bm != nil {
			ui.Image(c, *bm)
		} else {
			ui.Text(c, "[Image Content]").Muted()
		}
	case "file", "video":
		path := strings.SplitN(e.Content, "\n", 2)[0]
		if text, truncated, err := ReadTextFilePreview(path); err == nil {
			ui.Paragraph(c, text, 40)
			if truncated {
				ui.Text(c, strings.ReplaceAll(i18n.T("detail_truncated"), "{n}", itoa(TextPreviewMaxBytes))).Muted()
			}
		} else if d.Open != nil {
			ui.Text(c, path).Muted()
			if ui.Button(c, i18n.T("open_file_location")).Ghost().Clicked() {
				d.Open(e)
			}
			// Reveal was wired (app.go) but no button called it, so the
			// reveal_in_folder string sat unused: selecting the file in its
			// folder is a different action from opening it.
			if d.Reveal != nil && ui.Button(c, i18n.T("reveal_in_folder")).Ghost().Clicked() {
				d.Reveal(e)
			}
		} else {
			ui.Text(c, e.Content).Muted()
		}
	case "rich_text":
		mode := clipops.RichDisplay(e.Content, derefStr(e.HTMLContent), e.SourceApp, derefStr(e.SourceAppPath), "")
		if mode == clipops.RichDisplayImage {
			// The bitmap fallback: the attachment's thumbnail when it is
			// an image file, the file icon otherwise, the label last
			// (the review's minor #13 — a bare text line was the
			// placeholder).
			d.richImageFallback(c, e)
		} else {
			ui.Paragraph(c, e.Content, 40)
		}
	default:
		ui.Paragraph(c, e.Content, 40)
	}
}

// tagChip renders one tag as a pill badge and reports whether it was
// pressed (the removable-chip path, the review's minor #16). A Badge gives
// the chip its background, padding and radius; a bare muted text read as
// loose words, not as something you can act on.
func tagChip(c ui.C, tag string) bool {
	return ui.Badge(c, tag).FontSize(11).Clicked()
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func timeLabelFor(e store.Entry) string {
	m := &MainModel{}
	return m.TimeLabel(e)
}

// thumbnailFor renders an image entry's thumbnail (the thumbs package caches
// it on disk; a failure shows the placeholder).
func thumbnailFor(c ui.C, e store.Entry) *ui.Bitmap {
	if e.ContentType != "image" || e.Content == "" || strings.HasPrefix(e.Content, "data:") {
		return nil
	}
	bm, err := thumbs.Thumbnail(e.Content, thumbs.MaxSide)
	if err != nil {
		return nil
	}
	return &bm
}

// richImageFallback renders the rich_text image-mode placeholder: the
// attachment's thumbnail when the source path is an image file, the file
// icon otherwise, and the type label when neither resolves.
func (d *DetailModel) richImageFallback(c ui.C, e store.Entry) {
	path := strings.TrimSpace(e.Content)
	if path != "" {
		if bm, err := thumbs.Thumbnail(path, 320); err == nil {
			ui.Image(c, bm)
			return
		}
		if bm, err := app.FileIcon(path, 64); err == nil {
			ui.Image(c, bm)
			return
		}
	}
	ui.Text(c, i18n.T("type_rich_text")).Muted()
}
