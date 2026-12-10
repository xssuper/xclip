package uiapp

import (
	"encoding/json"
	"strings"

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

	// P2 keys, named as TieZ's settings table names them.
	keyDeleteAfterPaste    = "app.delete_after_paste"
	keyMoveToTopAfterPaste = "app.move_to_top_after_paste"
	keyClickCopyOnly       = "app.click_copy_only"
	keyPrivacyProtection   = "app.privacy_protection"
	keyPrivacyKinds        = "app.privacy_protection_kinds"
	keyPrivacyCustomRules  = "app.privacy_protection_custom_rules"
	keySequentialMode      = "app.sequential_mode"
	keySequentialHotkey    = "app.sequential_hotkey"
	keyPlainPasteHotkey    = "app.plain_paste_hotkey"
	keyQuickPasteModifier  = "app.quick_paste_modifier"
	keyArrowKeySelection   = "app.arrow_key_selection"
	keyCaptureFiles        = "app.capture_files"
	keyCaptureRichText     = "app.capture_rich_text"
	keyEmojiFavorites      = "app.emoji_favorites"
)

// Defaults match TieZ's Windows defaults (setup.rs / settings_cmd.rs).
const (
	defaultOpenHotkey   = "Alt+C"
	defaultSearchHotkey = "Alt+F"
	defaultMaxHistory   = 500

	defaultSequentialHotkey   = "Alt+V"
	defaultPlainPasteHotkey   = "Alt+Shift+V"
	defaultQuickPasteModifier = "disabled"
	defaultPrivacyKinds       = "phone,idcard,email,secret"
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

	// P2 behaviour flags and values (TieZ key names in the const block).
	DeleteAfterPaste    bool     // delete a plain entry after pasting it
	MoveToTopAfterPaste bool     // pasted entry moves to the top
	ClickCopyOnly       bool     // a click only copies; no simulated paste
	PrivacyProtection   bool     // tag sensitive content
	PrivacyKinds        []string // url/phone/idcard/email/secret/password
	PrivacyCustomRules  []string // user regexes
	SequentialMode      bool     // sequential paste queue on
	SequentialHotkey    string
	PlainPasteHotkey    string
	QuickPasteModifier  string   // ctrl/alt/shift/win/disabled
	ArrowKeySelection   bool     // arrow keys move the list choice
	CaptureFiles        bool     // capture file copies
	CaptureRichText     bool     // capture HTML alongside text
	EmojiFavorites      []string // favourite image paths (settings JSON + emoji_favorites/)
}

// LoadSettings reads the settings row by row, falling back to TieZ's defaults.
func LoadSettings(s *store.Store) *Settings {
	st := &Settings{
		Language:            "zh",
		OpenHotkey:          defaultOpenHotkey,
		SearchHotkey:        defaultSearchHotkey,
		Dedup:               true,
		Persistence:         true,
		MaxHistory:          defaultMaxHistory,
		MoveToTopAfterPaste: true,
		ArrowKeySelection:   true,
		CaptureFiles:        true,
		SequentialHotkey:    defaultSequentialHotkey,
		PlainPasteHotkey:    defaultPlainPasteHotkey,
		QuickPasteModifier:  defaultQuickPasteModifier,
		PrivacyKinds:        splitCSV(defaultPrivacyKinds),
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
	st.DeleteAfterPaste = boolSetting(s, keyDeleteAfterPaste, false)
	st.MoveToTopAfterPaste = boolSetting(s, keyMoveToTopAfterPaste, true)
	st.ClickCopyOnly = boolSetting(s, keyClickCopyOnly, false)
	st.PrivacyProtection = boolSetting(s, keyPrivacyProtection, false)
	st.SequentialMode = boolSetting(s, keySequentialMode, false)
	st.ArrowKeySelection = boolSetting(s, keyArrowKeySelection, true)
	st.CaptureFiles = boolSetting(s, keyCaptureFiles, true)
	st.CaptureRichText = boolSetting(s, keyCaptureRichText, false)
	if v, ok, err := s.SettingGet(keySequentialHotkey); err == nil && ok && v != "" {
		st.SequentialHotkey = v
	}
	if v, ok, err := s.SettingGet(keyPlainPasteHotkey); err == nil && ok && v != "" {
		st.PlainPasteHotkey = v
	}
	if v, ok, err := s.SettingGet(keyQuickPasteModifier); err == nil && ok && v != "" {
		st.QuickPasteModifier = v
	}
	if v, ok, err := s.SettingGet(keyPrivacyKinds); err == nil && ok && v != "" {
		st.PrivacyKinds = splitCSV(v)
	}
	if v, ok, err := s.SettingGet(keyPrivacyCustomRules); err == nil && ok && v != "" {
		st.PrivacyCustomRules = splitCSV(v)
	}
	st.EmojiFavorites = jsonList(s, keyEmojiFavorites)
	return st
}

// boolSetting reads a "true"/"1" flag with a default.
func boolSetting(s *store.Store, key string, def bool) bool {
	v, ok, err := s.SettingGet(key)
	if err != nil || !ok || v == "" {
		return def
	}
	return v == "true" || v == "1"
}

// splitCSV splits a comma list, trimming spaces and dropping empties.
func splitCSV(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// jsonList reads a JSON string array setting.
func jsonList(s *store.Store, key string) []string {
	v, ok, err := s.SettingGet(key)
	if err != nil || !ok || v == "" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(v), &out) == nil {
		return out
	}
	return nil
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
	_ = s.SettingSet(keyDeleteAfterPaste, boolText(st.DeleteAfterPaste))
	_ = s.SettingSet(keyMoveToTopAfterPaste, boolText(st.MoveToTopAfterPaste))
	_ = s.SettingSet(keyClickCopyOnly, boolText(st.ClickCopyOnly))
	_ = s.SettingSet(keyPrivacyProtection, boolText(st.PrivacyProtection))
	_ = s.SettingSet(keyPrivacyKinds, strings.Join(st.PrivacyKinds, ","))
	_ = s.SettingSet(keyPrivacyCustomRules, strings.Join(st.PrivacyCustomRules, ","))
	_ = s.SettingSet(keySequentialMode, boolText(st.SequentialMode))
	_ = s.SettingSet(keySequentialHotkey, st.SequentialHotkey)
	_ = s.SettingSet(keyPlainPasteHotkey, st.PlainPasteHotkey)
	_ = s.SettingSet(keyQuickPasteModifier, st.QuickPasteModifier)
	_ = s.SettingSet(keyArrowKeySelection, boolText(st.ArrowKeySelection))
	_ = s.SettingSet(keyCaptureFiles, boolText(st.CaptureFiles))
	_ = s.SettingSet(keyCaptureRichText, boolText(st.CaptureRichText))
	if data, err := json.Marshal(st.EmojiFavorites); err == nil {
		_ = s.SettingSet(keyEmojiFavorites, string(data))
	}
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
	declared map[string]bool
	// DataDir is shown by the data group's open-folder button.
	DataDir string
	// OpenDataFolder opens the data directory (the app wires app.OpenPath).
	OpenDataFolder func()
}

// NewSettingsModel loads the settings for a page. The declared snapshots start
// at the loaded values, so opening the page fires nothing; only a click flips.
func NewSettingsModel(s *store.Store, settings *Settings) *SettingsModel {
	return &SettingsModel{
		Store: settings, backend: s,
		declared: map[string]bool{
			"autostart": settings.Autostart, "dedup": settings.Dedup, "persistence": settings.Persistence,
			"deleteAfterPaste": settings.DeleteAfterPaste, "moveToTop": settings.MoveToTopAfterPaste,
			"clickCopyOnly": settings.ClickCopyOnly, "privacy": settings.PrivacyProtection,
			"sequential": settings.SequentialMode, "arrowKey": settings.ArrowKeySelection,
			"captureFiles": settings.CaptureFiles, "captureRich": settings.CaptureRichText,
		},
	}
}

// toggle flips a setting through the declared-snapshot pattern: the page
// declares every toggle each paint; the first paint that sees a difference
// persists once and fires the change hook.
func (m *SettingsModel) toggle(name string, value *bool, onFlip func()) bool {
	if m.declared[name] != *value {
		m.declared[name] = *value
		if onFlip != nil {
			onFlip()
		}
		return true
	}
	return false
}

// Page declares the settings window: general (language, autostart),
// clipboard (dedup, persistence, capture, paste policies), privacy
// (protection + kinds + custom rules), shortcuts (display) and data (open
// the data folder).
func (m *SettingsModel) Page(c ui.C) {
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).FillWidth().Pad(24).Gap(16).Children(func() {
			changed := false

			// ---- General ----
			ui.Text(c, i18n.T("general_settings")).FontSize(18).Bold()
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
			if m.toggle("autostart", &m.Store.Autostart, func() {
				if m.OnAutostart != nil {
					m.OnAutostart(m.Store.Autostart)
				}
			}) {
				changed = true
			}
			ui.Switch(c, &m.Store.Autostart, i18n.T("autostart"))

			// ---- Clipboard ----
			ui.Text(c, i18n.T("clipboard_settings")).FontSize(16).Bold()
			if m.toggle("dedup", &m.Store.Dedup, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.Dedup, i18n.T("merge_duplicates"))
			if m.toggle("persistence", &m.Store.Persistence, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.Persistence, i18n.T("persistent_storage"))
			if m.toggle("captureFiles", &m.Store.CaptureFiles, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.CaptureFiles, i18n.T("capture_files"))
			if m.toggle("captureRich", &m.Store.CaptureRichText, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.CaptureRichText, i18n.T("capture_rich_text"))

			// ---- Paste policies ----
			ui.Text(c, i18n.T("settings_section_paste")).FontSize(16).Bold()
			if m.toggle("deleteAfterPaste", &m.Store.DeleteAfterPaste, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.DeleteAfterPaste, i18n.T("delete_after_paste"))
			if m.toggle("moveToTop", &m.Store.MoveToTopAfterPaste, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.MoveToTopAfterPaste, i18n.T("move_to_top_after_paste"))
			if m.toggle("clickCopyOnly", &m.Store.ClickCopyOnly, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.ClickCopyOnly, i18n.T("click_copy_only"))
			if m.toggle("arrowKey", &m.Store.ArrowKeySelection, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.ArrowKeySelection, i18n.T("arrow_key_selection"))

			// ---- Privacy ----
			ui.Text(c, i18n.T("settings_section_privacy")).FontSize(16).Bold()
			if m.toggle("privacy", &m.Store.PrivacyProtection, nil) {
				changed = true
			}
			ui.Switch(c, &m.Store.PrivacyProtection, i18n.T("privacy_protection"))
			m.kindsRow(c)
			m.customRulesRow(c)

			// ---- Shortcuts (display) ----
			ui.Text(c, i18n.T("settings_section_shortcuts")).FontSize(16).Bold()
			ui.Text(c, i18n.T("global_hotkey")+": "+m.Store.OpenHotkey).Muted()
			ui.Text(c, i18n.T("search_hotkey_label")+": "+m.Store.SearchHotkey).Muted()
			ui.Text(c, i18n.T("sequential_paste_hotkey_label")+": "+m.Store.SequentialHotkey).Muted()
			ui.Text(c, i18n.T("plain_paste_hotkey_label")+": "+m.Store.PlainPasteHotkey).Muted()
			ui.Text(c, i18n.T("quick_paste_modifier")+": "+quickPasteModifierLabel(m.Store.QuickPasteModifier)).Muted()

			// ---- Data ----
			ui.Text(c, i18n.T("data_management")).FontSize(16).Bold()
			if m.OpenDataFolder != nil && ui.Button(c, i18n.T("open_data_folder")).Outline().Clicked() {
				m.OpenDataFolder()
			}

			if changed {
				m.persist()
			}
		})
	})
}

// kindsRow declares the privacy kinds as a row of switches (the six kinds
// TieZ knows; custom rules cover the rest).
func (m *SettingsModel) kindsRow(c ui.C) {
	kinds := []struct{ key, label string }{
		{"url", i18n.T("privacy_kind_url")},
		{"phone", i18n.T("privacy_kind_phone")},
		{"idcard", i18n.T("privacy_kind_idcard")},
		{"email", i18n.T("privacy_kind_email")},
		{"secret", i18n.T("privacy_kind_secret")},
		{"password", i18n.T("privacy_kind_password")},
	}
	has := func(k string) bool {
		for _, existing := range m.Store.PrivacyKinds {
			if existing == k {
				return true
			}
		}
		return false
	}
	for _, kind := range kinds {
		on := has(kind.key)
		ui.Switch(c, &on, kind.label)
		if on != has(kind.key) {
			// The switch wrote &on; rebuild the kinds list from the widgets'
			// current values on the next paint instead: track through a
			// map the page keeps.
			m.setKind(kind.key, on)
		}
	}
}

func (m *SettingsModel) setKind(key string, on bool) {
	var out []string
	for _, k := range m.Store.PrivacyKinds {
		if k != key {
			out = append(out, k)
		}
	}
	if on {
		out = append(out, key)
	}
	m.Store.PrivacyKinds = out
}

// customRulesRow declares the custom regex rules as a text area (one per line).
func (m *SettingsModel) customRulesRow(c ui.C) {
	ui.Text(c, i18n.T("privacy_protection_custom_rules")).Muted()
	joined := strings.Join(m.Store.PrivacyCustomRules, "\n")
	rules := ui.TextArea(c, &joined, "", i18n.T("privacy_protection_custom_rules_placeholder"))
	_ = rules
	if strings.Join(m.Store.PrivacyCustomRules, "\n") != joined {
		m.Store.PrivacyCustomRules = splitLines(joined)
	}
}

func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func quickPasteModifierLabel(modifier string) string {
	switch modifier {
	case "ctrl", "control":
		return i18n.T("quick_paste_modifier_ctrl")
	case "alt", "option":
		return i18n.T("quick_paste_modifier_alt")
	case "shift":
		return i18n.T("quick_paste_modifier_shift")
	case "win", "command", "meta", "super":
		return i18n.T("quick_paste_modifier_win")
	default:
		return i18n.T("quick_paste_modifier_disabled")
	}
}

func (m *SettingsModel) persist() {
	m.Store.Save(m.backend)
	if m.OnSave != nil {
		m.OnSave()
	}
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
