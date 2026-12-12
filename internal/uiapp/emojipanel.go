package uiapp

import (
	"strings"

	"github.com/vivaui/viva/ui"

	"xclip/internal/emojidata"
	"xclip/internal/i18n"
	"xclip/internal/store"
	"xclip/internal/thumbs"
)

// EmojiPanelModel is the emoji window: grouped browsing, click to copy
// (optionally with a simulated paste), and image favourites stored under
// <data>/emoji_favorites. Ported from XClip's EmojiPanel.tsx.
type EmojiPanelModel struct {
	Store     *store.Store
	DataDir   string
	Tab       string // "emoji" | "favorites"
	Query     string
	Favorites []string // paths of favourite images

	// Paste writes an emoji back to the clipboard (the app wires
	// clipops.Paste with simulate); nil copies only.
	Paste func(content string) error
	// PasteImage writes a favourite's bytes as an image (the app wires
	// SetClipboardImage); nil falls back to the path text.
	PasteImage func(path string) error
	// RemoveFavourite drops a favourite cell (the app wires it to the
	// model's RemoveFavorite); nil hides the remove button.
	RemoveFavourite func(path string)

	// AddFromClipboard favours whatever image is on the clipboard now (the app
	// wires it); without it the favourites page could only remove.
	AddFromClipboard func() error
	// AddError is why the last AddFromClipboard failed, shown under the button
	// (an empty string hides the line).
	AddError string
	// OnChange repaints.
	OnChange func()
}

// NewEmojiPanelModel loads the favourites from settings and disk.
func NewEmojiPanelModel(s *store.Store, dataDir string) *EmojiPanelModel {
	m := &EmojiPanelModel{Store: s, DataDir: dataDir, Tab: "emoji"}
	st := LoadSettings(s)
	m.Favorites = st.EmojiFavorites
	// Merge favourites found on disk that settings lost (XClip does the same).
	if disk := listFavoritePaths(dataDir); len(disk) > 0 {
		merged := append([]string{}, m.Favorites...)
		seen := map[string]bool{}
		for _, p := range merged {
			seen[p] = true
		}
		for _, p := range disk {
			if !seen[p] {
				merged = append(merged, p)
			}
		}
		m.Favorites = merged
	}
	return m
}

// Page declares the emoji window.
func (m *EmojiPanelModel) Page(c ui.C) {
	ui.Column(c).Fill().Pad(16).Gap(10).Children(func() {
		// Tabs + search.
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			tabs := []string{"emoji", "favorites"}
			tab := ui.Choice(c, &m.Tab, tabs, func(t string) string {
				if t == "favorites" {
					return i18n.T("emoji_favorites")
				}
				return i18n.T("emoji_tab")
			})
			_ = tab
			search := ui.TextField(c, &m.Query, "", i18n.T("search")).Grow(1)
			_ = search
		})

		if m.Tab == "favorites" {
			m.favoritesPage(c)
			return
		}
		m.emojiPage(c)
	})
}

func (m *EmojiPanelModel) emojiPage(c ui.C) {
	locale := emojidata.LocaleIndex(string(i18n.Current()))
	query := strings.ToLower(strings.TrimSpace(m.Query))
	ui.Scroll(c).Grow(1).Children(func() {
		for _, g := range emojidata.Groups() {
			emojis := g.Emojis
			if query != "" {
				filtered := emojis[:0:0]
				for _, e := range emojis {
					if emojiMatches(e, query, locale) {
						filtered = append(filtered, e)
					}
				}
				if len(filtered) == 0 {
					continue
				}
				emojis = filtered
			}
			ui.Text(c, groupLabel(g.Name)).Muted().FontSize(12)
			ui.Grid(c, 44).Gap(4).Children(func() {
				for _, e := range emojis {
					m.emojiButton(c, e, locale)
				}
			})
		}
	})
}

// emojiMatches reports whether an emoji matches a search query: the emoji
// character itself, or its name in ANY of the three languages (a search is
// language-agnostic — users type "Grinning" or "大笑" alike).
func emojiMatches(emoji, query string, locale int) bool {
	if strings.Contains(emoji, query) {
		return true
	}
	for i := 0; i < 3; i++ {
		if i == locale {
			continue
		}
		if name := emojidata.Name(emoji, i); name != "" &&
			strings.Contains(strings.ToLower(name), query) {
			return true
		}
	}
	name := emojidata.Name(emoji, locale)
	return name != "" && strings.Contains(strings.ToLower(name), query)
}

func (m *EmojiPanelModel) emojiButton(c ui.C, emoji string, locale int) {
	if ui.Button(c, emoji).Ghost().Tooltip(emojidata.Name(emoji, locale)).Clicked() {
		m.insert(emoji)
	}
}

func (m *EmojiPanelModel) insert(emoji string) {
	if m.Paste != nil {
		_ = m.Paste(emoji)
	}
	if m.OnChange != nil {
		m.OnChange()
	}
}

func (m *EmojiPanelModel) favoritesPage(c ui.C) {
	if len(m.Favorites) == 0 {
		ui.Column(c).Fill().Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("emoji_favorites_empty")).Muted()
			// AddFavorite had no production caller, so a new user's favourites
			// page stayed empty forever: give them a way to add one.
			if m.AddFromClipboard != nil {
				if ui.Button(c, i18n.T("emoji_favourite_clipboard")).Ghost().Clicked() {
					m.addFromClipboard()
				}
				m.addErrorLine(c)
			}
		})
		return
	}
	// With favourites present, the same action stays reachable from the header.
	if m.AddFromClipboard != nil {
		if ui.Button(c, i18n.T("emoji_favourite_clipboard")).Ghost().Clicked() {
			m.addFromClipboard()
		}
		m.addErrorLine(c)
	}
	ui.Scroll(c).Grow(1).Children(func() {
		ui.Grid(c, 64).Gap(6).Children(func() {
			for i, path := range m.Favorites {
				// Key each row by its position: a row added or removed above
				// must not move a click to the wrong favourite.
				row := ui.Row(c.KeyInt(i))
				_ = row
				// The favourite's own thumbnail, not a generic glyph: a grid
				// of identical 🖼 placeholders told you nothing about which
				// image was which. A button with children keeps the click.
				cell := ui.Button(c, "").Ghost().Tooltip(path)
				if bm, err := thumbs.Thumbnail(path, favoriteThumbPx); err == nil {
					// Without a size viva lays an image out at 16×16: the
					// grid showed smudges in 64px cells.
					cell.Children(func() { ui.Image(c, bm).Size(favoriteThumbPx, favoriteThumbPx) })
				} else {
					cell.Children(func() { ui.Text(c, "🖼") })
				}
				if cell.Clicked() {
					m.insertFileFavorite(path)
				}
				// The review's important #7: favourites had no remove path.
				if m.RemoveFavourite != nil &&
					ui.Button(c, "✕").Ghost().Tooltip(i18n.T("delete")).Clicked() {
					m.RemoveFavourite(path)
					if m.OnChange != nil {
						m.OnChange()
					}
				}
			}
		})
	})
}

// groupLabel maps an emoji-data group name to its locale key (the packs
// carry emoji_group_* for all ten; XClip does the same through
// EMOJI_GROUP_LABEL_KEYS). An unmapped name renders as-is.
var groupNameKeys = map[string]string{
	"常用": "emoji_group_frequent",
	"表情": "emoji_group_smileys",
	"人物": "emoji_group_people",
	"手势": "emoji_group_gestures",
	"动物": "emoji_group_animals",
	"美食": "emoji_group_food",
	"活动": "emoji_group_activities",
	"旅行": "emoji_group_travel",
	"物品": "emoji_group_objects",
	"符号": "emoji_group_symbols",
}

func groupLabel(name string) string {
	if key, ok := groupNameKeys[name]; ok {
		return i18n.T(key)
	}
	return name
}

// favoriteThumbPx is the favourite grid's thumbnail size (the 64px cells
// minus their padding).
const favoriteThumbPx = 56

// addFromClipboard favourites the clipboard's image, keeping a failure on the
// model: clicking the button with text on the clipboard used to do nothing at
// all, with no hint why.
func (m *EmojiPanelModel) addFromClipboard() {
	if m.AddFromClipboard == nil {
		return
	}
	if err := m.AddFromClipboard(); err != nil {
		m.AddError = strings.ReplaceAll(i18n.T("emoji_favourite_clipboard_failed"), "{e}", err.Error())
		return
	}
	m.AddError = ""
	if m.OnChange != nil {
		m.OnChange()
	}
}

// addErrorLine shows why the last add failed, if one did.
func (m *EmojiPanelModel) addErrorLine(c ui.C) {
	if m.AddError != "" {
		ui.Text(c, m.AddError).Muted().FontSize(11)
	}
}

func (m *EmojiPanelModel) insertFileFavorite(path string) {
	// XClip pastes the favourite's CONTENT (the image), not its path.
	if m.PasteImage != nil {
		if err := m.PasteImage(path); err == nil {
			if m.OnChange != nil {
				m.OnChange()
			}
			return
		}
	}
	if m.Paste != nil {
		_ = m.Paste(path)
	}
	if m.OnChange != nil {
		m.OnChange()
	}
}

// AddFavorite stores an image as a favourite (content-addressed fav_<hash>.<ext>
// under <data>/emoji_favorites, deduplicated) and records it in settings.
func (m *EmojiPanelModel) AddFavorite(data []byte, ext string) (string, error) {
	path, err := saveFavoriteBytes(m.DataDir, data, ext)
	if err != nil {
		return "", err
	}
	for _, p := range m.Favorites {
		if p == path {
			return path, nil
		}
	}
	m.Favorites = append(m.Favorites, path)
	m.persistFavorites()
	return path, nil
}

// RemoveFavorite drops a favourite and deletes its file.
func (m *EmojiPanelModel) RemoveFavorite(path string) {
	var kept []string
	for _, p := range m.Favorites {
		if p != path {
			kept = append(kept, p)
			continue
		}
		_ = removeFile(path)
	}
	m.Favorites = kept
	m.persistFavorites()
}

func (m *EmojiPanelModel) persistFavorites() {
	st := LoadSettings(m.Store)
	st.EmojiFavorites = m.Favorites
	st.Save(m.Store)
}

// listFavoritePaths returns the favourite image files on disk.
func listFavoritePaths(dataDir string) []string {
	dir := favoritesDir(dataDir)
	paths, err := favoritePathsIn(dir)
	if err != nil {
		return nil
	}
	return paths
}
