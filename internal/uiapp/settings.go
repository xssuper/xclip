package uiapp

import (
	"github.com/vivaui/viva/ui"

	"tiez/internal/i18n"
	"tiez/internal/store"
)

// Settings keys, named as TieZ's settings table names them.
const (
	keyLanguage     = "app.language"
	keyOpenHotkey   = "app.hotkey"
	keySearchHotkey = "app.search_hotkey"
	keyAutostart    = "app.autostart"
	keyDedup        = "app.deduplication"
	keyPersistence  = "app.persistence"
	keyMaxHistory   = "app.max_history"
	keyAutoPaste    = "app.auto_paste"
)

// Defaults match TieZ's Windows defaults (setup.rs / settings_cmd.rs).
const (
	defaultOpenHotkey   = "Alt+C"
	defaultSearchHotkey = "Alt+F"
	defaultMaxHistory   = 500
)

// Settings is the P1 settings surface: language, hotkeys, dedup, persistence,
// autostart, the history cap and simulated paste. Every field reads and writes
// the store, so a change survives a restart without extra plumbing.
type Settings struct {
	Language     string
	OpenHotkey   string
	SearchHotkey string
	Autostart    bool
	Dedup        bool
	Persistence  bool
	MaxHistory   int
	// AutoPaste sends Ctrl+V after the write-back (TieZ's paste-method chain);
	// off keeps the content on the clipboard for the user's own keys.
	AutoPaste bool
}

// LoadSettings reads the settings row by row, falling back to TieZ's defaults.
func LoadSettings(s *store.Store) *Settings {
	st := &Settings{
		Language:     "zh",
		OpenHotkey:   defaultOpenHotkey,
		SearchHotkey: defaultSearchHotkey,
		Dedup:        true,
		Persistence:  true,
		MaxHistory:   defaultMaxHistory,
	}
	if v, ok, err := s.SettingGet(keyLanguage); err == nil && ok && v != "" {
		st.Language = v
	}
	if v, ok, err := s.SettingGet(keyOpenHotkey); err == nil && ok && v != "" {
		st.OpenHotkey = v
	}
	if v, ok, err := s.SettingGet(keySearchHotkey); err == nil && ok && v != "" {
		st.SearchHotkey = v
	}
	if v, ok, err := s.SettingGet(keyAutostart); err == nil && ok {
		st.Autostart = v == "true" || v == "1"
	}
	if v, ok, err := s.SettingGet(keyDedup); err == nil && ok {
		st.Dedup = v == "true" || v == "1"
	}
	if v, ok, err := s.SettingGet(keyPersistence); err == nil && ok {
		st.Persistence = v == "true" || v == "1"
	}
	if v, ok, err := s.SettingGet(keyMaxHistory); err == nil && ok {
		if n := parseIntSafe(v); n > 0 {
			st.MaxHistory = n
		}
	}
	if v, ok, err := s.SettingGet(keyAutoPaste); err == nil && ok {
		st.AutoPaste = v == "true" || v == "1"
	}
	return st
}

// Save writes every field back.
func (st *Settings) Save(s *store.Store) {
	_ = s.SettingSet(keyLanguage, st.Language)
	_ = s.SettingSet(keyOpenHotkey, st.OpenHotkey)
	_ = s.SettingSet(keySearchHotkey, st.SearchHotkey)
	_ = s.SettingSet(keyAutostart, boolText(st.Autostart))
	_ = s.SettingSet(keyDedup, boolText(st.Dedup))
	_ = s.SettingSet(keyPersistence, boolText(st.Persistence))
	if st.MaxHistory > 0 {
		_ = s.SettingSet(keyMaxHistory, itoa(st.MaxHistory))
	}
	_ = s.SettingSet(keyAutoPaste, boolText(st.AutoPaste))
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func parseIntSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// SettingsModel is the settings window's page state: the language, hotkey
// display and toggle group (Task 10's P1-minimal panel).
type SettingsModel struct {
	Store       *Settings
	backend     *store.Store
	OnSave      func()     // re-register hotkeys, re-translate the UI
	OnAutostart func(bool) // the app wires app.SetAutostart here

	// declared snapshots the toggle values as the last paint declared them,
	// so a click that flips one is detected exactly once (Switch writes the
	// bound value; there is no Changed() on it).
	declaredAutostart   bool
	declaredDedup       bool
	declaredPersistence bool
}

// NewSettingsModel loads the settings for a page. The declared snapshots start
// at the loaded values, so opening the page fires nothing; only a click flips.
func NewSettingsModel(s *store.Store, settings *Settings) *SettingsModel {
	return &SettingsModel{
		Store: settings, backend: s,
		declaredAutostart:   settings.Autostart,
		declaredDedup:       settings.Dedup,
		declaredPersistence: settings.Persistence,
	}
}

// Page declares the settings window.
func (m *SettingsModel) Page(c ui.C) {
	ui.Column(c).Fill().Pad(24).Gap(16).Children(func() {
		ui.Text(c, i18n.T("general_settings")).FontSize(18).Bold()

		// Language.
		ui.Text(c, i18n.T("language")).Muted()
		langs := []string{"zh", "en", "tw"}
		lang := m.Store.Language
		box := ui.Select(c, &lang, langs, languageLabel)
		if _, ok := box.Picked(); ok && lang != m.Store.Language {
			m.Store.Language = lang
			i18n.Set(i18n.Locale(lang))
			m.Store.Save(m.backend)
			if m.OnSave != nil {
				m.OnSave()
			}
		}

		// Hotkeys (read-only display in P1; editing lands with the full panel).
		ui.Text(c, i18n.T("global_hotkey")+": "+m.Store.OpenHotkey).Muted()
		ui.Text(c, i18n.T("search_hotkey_label")+": "+m.Store.SearchHotkey).Muted()

		// Toggles: a flip against the last declared value persists once.
		changed := false
		if m.declaredAutostart != m.Store.Autostart {
			m.declaredAutostart = m.Store.Autostart
			changed = true
			if m.OnAutostart != nil {
				m.OnAutostart(m.Store.Autostart)
			}
		}
		toggleRow(c, m, i18n.T("autostart"), &m.Store.Autostart)
		if m.declaredDedup != m.Store.Dedup {
			m.declaredDedup = m.Store.Dedup
			changed = true
		}
		toggleRow(c, m, i18n.T("merge_duplicates"), &m.Store.Dedup)
		if m.declaredPersistence != m.Store.Persistence {
			m.declaredPersistence = m.Store.Persistence
			changed = true
		}
		toggleRow(c, m, i18n.T("persistent_storage"), &m.Store.Persistence)
		if changed {
			m.persist()
		}
	})
}

func (m *SettingsModel) persist() {
	m.Store.Save(m.backend)
	if m.OnSave != nil {
		m.OnSave()
	}
}

// toggleRow declares a labelled switch and reports whether it changed.
func toggleRow(c ui.C, m *SettingsModel, label string, value *bool) bool {
	before := *value
	box := ui.Switch(c, value, label)
	_ = box
	return *value != before
}

func languageLabel(l string) string {
	switch l {
	case "zh":
		return "简体中文"
	case "en":
		return "English"
	case "tw":
		return "繁體中文"
	}
	return l
}

// NoteModel is the note editor window's state: one entry's remark. Text is
// seeded from the entry's existing note (openNoteFor does it), so editing
// shows what is there; Confirm saves and Cancel closes, both through Close,
// which the app wires to the window's Close.
type NoteModel struct {
	Store  *store.Store
	Entry  store.Entry
	Text   string
	OnSave func(note string)
	// Close ends the window; openNoteFor wires it to the window's Close.
	Close func()
}

// Page declares the note window.
func (m *NoteModel) Page(c ui.C) {
	ui.Column(c).Fill().Pad(24).Gap(12).Children(func() {
		ui.Text(c, i18n.T("edit_note")).FontSize(16).Bold()
		ui.TextArea(c, &m.Text, "", i18n.T("note_placeholder"))
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, i18n.T("confirm")).Clicked() {
				if m.OnSave != nil {
					m.OnSave(m.Text)
				}
				if m.Close != nil {
					m.Close()
				}
			}
			if ui.Button(c, i18n.T("cancel")).Ghost().Clicked() {
				if m.Close != nil {
					m.Close()
				}
			}
		})
	})
}
