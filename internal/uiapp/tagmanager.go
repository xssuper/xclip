package uiapp

import (
	"sort"
	"strings"

	"github.com/vivaui/viva/base"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

// TagManagerModel is the tag manager window: every tag with its entry count,
// rename, delete-from-all, create, and colours. Ported from XClip's
// TagManager.tsx (create/rename/delete/sort-by-count/colours).
type TagManagerModel struct {
	Store    *store.Store
	Tags     []store.TagInfo
	NewName  string
	Renaming string // the tag being renamed, "" when none
	RenameTo string
	// OnChange repaints the main list (tags may show there).
	OnChange func()
	// Notify surfaces a failed rename (the store's error, as a body) — the
	// review's important #6: it used to vanish.
	Notify func(title, body string)
}

// NewTagManagerModel loads the tag list.
func NewTagManagerModel(s *store.Store) *TagManagerModel {
	m := &TagManagerModel{Store: s}
	m.reload()
	return m
}

func (m *TagManagerModel) reload() {
	info, err := m.Store.TagInfo()
	if err != nil {
		return
	}
	// Count order first (XClip sorts by count desc), then name.
	sort.Slice(info, func(i, j int) bool {
		if info[i].Count != info[j].Count {
			return info[i].Count > info[j].Count
		}
		return info[i].Name < info[j].Name
	})
	m.Tags = info
}

// Page declares the tag manager window.
func (m *TagManagerModel) Page(c ui.C) {
	ui.Column(c).Fill().Pad(24).Gap(12).Children(func() {
		ui.Text(c, i18n.T("tag_manager")).FontSize(18).Bold()

		// Create.
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.TextField(c, &m.NewName, "", i18n.T("add_tag")).Grow(1)
			if ui.Button(c, i18n.T("confirm")).Clicked() {
				if name := strings.TrimSpace(m.NewName); name != "" {
					_ = m.Store.CreateTag(name)
					m.NewName = ""
					m.reload()
					m.changed()
				}
			}
		})

		// The list.
		ui.Scroll(c).Grow(1).Children(func() {
			for i := range m.Tags {
				ti := m.Tags[i]
				ui.Row(c.KeyInt(int64Key(i))).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					color := parseColor(ti.Color)
					ui.ColorSwatch(c, color, false, ti.Name)
					ui.Text(c, ti.Name).Grow(1)
					ui.Text(c, itoa(ti.Count)).Muted()
					if m.Renaming == ti.Name {
						ui.TextField(c, &m.RenameTo, ti.Name, i18n.T("rename")).Grow(1)
						if ui.Button(c, i18n.T("confirm")).Clicked() {
							m.commitRename(ti.Name)
						}
					} else {
						if ui.Button(c, i18n.T("rename")).Ghost().Clicked() {
							m.Renaming = ti.Name
							m.RenameTo = ti.Name
						}
						if ui.Button(c, i18n.T("delete")).Ghost().Destructive().Clicked() {
							_, _ = m.Store.DeleteTagFromAll(ti.Name)
							m.reload()
							m.changed()
						}
					}
				})
			}
			if len(m.Tags) == 0 {
				ui.Text(c, i18n.T("no_items")).Muted()
			}
		})
	})
}

func (m *TagManagerModel) commitRename(oldName string) {
	newName := strings.TrimSpace(m.RenameTo)
	m.Renaming = ""
	m.RenameTo = ""
	if newName == "" || newName == oldName {
		return
	}
	if err := m.Store.RenameTag(oldName, newName); err != nil {
		// The review's important #6: the error used to vanish and the UI
		// silently kept the old name. Surface it through the notify hook.
		if m.Notify != nil {
			m.Notify(i18n.T("app_name"), err.Error())
		}
	}
	m.reload()
	m.changed()
}

func (m *TagManagerModel) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

// int64Key names a row for the list keys (index-based; the manager is small).
func int64Key(i int) int { return i }

// parseColor turns a stored colour into a ui.Color; empty/invalid → neutral.
func parseColor(s string) ui.Color {
	if s == "" {
		return ui.Color{}
	}
	if col, ok := base.ParseColorHex(s, false); ok {
		return col
	}
	return ui.Color{}
}
