package uiapp

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/imps"
	"xclip/internal/store"
	"xclip/internal/xfer"
)

// Settings keys, named as XClip's settings table names them.
const (
	keyLanguage     = "app.language"
	keyOpenHotkey   = "app.hotkey"
	keySearchHotkey = "app.search_hotkey"
	keyAutostart    = "app.autostart"
	keyDedup        = "app.deduplication"
	keyPersistence  = "app.persistence"
	keyMaxHistory   = "app.max_history"
	keyAutoPaste    = "app.auto_paste"
	keySplitView    = "app.split_view"

	// P2 keys, named as XClip's settings table names them.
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
	keySoundEnabled        = "app.sound_enabled"
	keySoundPasteEnabled   = "app.sound_paste_enabled"
	keySoundVolume         = "app.sound_volume"
	keyEdgeDocking         = "app.edge_docking"
	keyTheme               = "app.theme"
	keySettingsTab         = "app.settings_tab"

	// P3 sync keys, named as XClip's settings table names them. Passwords and
	// the E2E key live in the OS secret store, not here.
	keyCloudSyncEnabled          = "cloud_sync_enabled"
	keyCloudSyncURL              = "cloud_sync_webdav_url"
	keyCloudSyncUser             = "cloud_sync_webdav_username"
	keyCloudSyncBasePath         = "cloud_sync_webdav_base_path"
	keyCloudSyncIntervalSec      = "cloud_sync_interval_sec"
	keyCloudSyncSnapshotInterval = "cloud_sync_snapshot_interval_min"
	keyCloudSyncContentPrefs     = "cloud_sync_content_prefs"
	keyMqttEnabled               = "mqtt_enabled"
	keyMqttServer                = "mqtt_server"
	keyMqttPort                  = "mqtt_port"
	keyMqttUser                  = "mqtt_username"
	keyMqttTopic                 = "mqtt_topic"
	keyMqttNotification          = "mqtt_notification_enabled"
	keyE2EFingerprint            = "e2e_key_fingerprint"
)

// P3 defaults (XClip cloud_sync.rs constants; the HTTP provider is off in
// upstream too, so WebDAV is the only target).
const (
	defaultCloudSyncIntervalSec      = 120
	minCloudSyncIntervalSec          = 5
	maxCloudSyncIntervalSec          = 3600
	defaultSnapshotIntervalMin       = 720
	minSnapshotIntervalMin           = 5
	maxSnapshotIntervalMin           = 1440
	defaultCloudSyncBasePath         = "xclip-sync"
	defaultMqttPort                  = 443
	defaultCloudSyncContentPrefsJSON = `{"text":true,"image":true,"file_path":true,"emoji":true}`
)

// ContentPrefs is XClip's CloudSyncContentPrefs: which content types sync.
type ContentPrefs struct {
	Text     bool `json:"text"`
	Image    bool `json:"image"`
	FilePath bool `json:"file_path"`
	Emoji    bool `json:"emoji"`
}

func defaultContentPrefs() ContentPrefs {
	return ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
}

// Includes reports whether a content type syncs under these prefs.
func (p ContentPrefs) Includes(contentType string) bool {
	switch contentType {
	case "image":
		return p.Image
	case "file", "video":
		return p.FilePath
	case "emoji_sync":
		return p.Emoji
	case "text", "code", "url", "rich_text":
		return p.Text
	}
	return false
}

// Widens reports whether `p` syncs a type `before` left out (a widened prefs
// forces a full re-pull).
func (p ContentPrefs) Widens(before ContentPrefs) bool {
	return (p.Text && !before.Text) || (p.Image && !before.Image) ||
		(p.FilePath && !before.FilePath) || (p.Emoji && !before.Emoji)
}

// Defaults match XClip's Windows defaults (setup.rs / settings_cmd.rs).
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
	// AutoPaste sends Ctrl+V after the write-back (XClip's paste-method chain);
	// off keeps the content on the clipboard for the user's own keys.
	AutoPaste bool
	// SplitView shows the detail pane beside the list (the review's critical
	// #1: the pane existed but nothing turned it on).
	SplitView bool
	// Tab is the settings page the strip shows (settingsTab*). The settings are
	// one page per group now, so which one the window opens on is worth
	// remembering: reopening Settings should land where the user left it.
	Tab string

	// P2 behaviour flags and values (XClip key names in the const block).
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
	// P5 sound: master switch, paste-specific switch, and 0-1 volume
	// (app.sound_volume stores a raw number; >1 is an old 0-100 percentage).
	SoundEnabled      bool
	SoundPasteEnabled bool
	SoundVolume       float64
	// Theme is the look mode: "auto" (follow the system), "light" or "dark"
	// (P4). Anything else normalizes to "auto".
	Theme string
	// EdgeDocking tucks the main window past a screen edge and reveals it
	// again when it comes back (P5; app.edge_docking, default off).
	EdgeDocking bool

	// P3 sync surface. Passwords and the E2E key are secrets (see Secrets),
	// never fields here.
	CloudSyncEnabled          bool
	CloudSyncURL              string
	CloudSyncUser             string
	CloudSyncBasePath         string
	CloudSyncIntervalSec      int
	CloudSyncSnapshotInterval int // minutes
	CloudSyncContent          ContentPrefs
	MqttEnabled               bool
	MqttServer                string
	MqttPort                  int
	MqttUser                  string
	MqttTopic                 string
	MqttNotification          bool
	E2EFingerprint            string // shown after the key is set; the key itself is a secret
}

// normalizeTheme maps a stored theme value to one of auto/light/dark,
// falling back to auto for anything else (an old or hand-edited value).
func normalizeTheme(v string) string {
	switch v {
	case "light", "dark":
		return v
	default:
		return "auto"
	}
}

// LoadSettings reads the settings row by row, falling back to XClip's defaults.
func LoadSettings(s *store.Store) *Settings {
	st := &Settings{
		Language:     "zh",
		Theme:        "auto",
		OpenHotkey:   defaultOpenHotkey,
		SearchHotkey: defaultSearchHotkey,
		Dedup:        true,
		Persistence:  true,
		MaxHistory:   defaultMaxHistory,
		// XClip's CHANGED_DEFAULTS: move_to_top is OFF for fresh installs and
		// ON for libraries that predate the setting (database.rs:272). The
		// store's row presence is the discriminator: a library WITH the key
		// keeps its value; one without gets the fresh-install default.
		MoveToTopAfterPaste: false,
		ArrowKeySelection:   true,
		CaptureFiles:        true,
		SplitView:           false,
		SequentialHotkey:    defaultSequentialHotkey,
		PlainPasteHotkey:    defaultPlainPasteHotkey,
		QuickPasteModifier:  defaultQuickPasteModifier,
		PrivacyKinds:        splitCSV(defaultPrivacyKinds),
		SoundEnabled:        true,
		SoundPasteEnabled:   true,
		SoundVolume:         1.0,
	}
	if v, ok, err := s.SettingGet(keyLanguage); err == nil && ok && v != "" {
		st.Language = v
	}
	if v, ok, err := s.SettingGet(keySettingsTab); err == nil && ok && v != "" {
		st.Tab = settingsTabOf(v)
	}
	st.CloudSyncEnabled = settingBool(s, keyCloudSyncEnabled)
	st.CloudSyncURL = settingString(s, keyCloudSyncURL)
	st.CloudSyncUser = settingString(s, keyCloudSyncUser)
	st.CloudSyncBasePath = settingString(s, keyCloudSyncBasePath)
	if st.CloudSyncBasePath == "" {
		st.CloudSyncBasePath = defaultCloudSyncBasePath
	}
	st.CloudSyncIntervalSec = settingIntClamped(s, keyCloudSyncIntervalSec, defaultCloudSyncIntervalSec, minCloudSyncIntervalSec, maxCloudSyncIntervalSec)
	st.CloudSyncSnapshotInterval = settingIntClamped(s, keyCloudSyncSnapshotInterval, defaultSnapshotIntervalMin, minSnapshotIntervalMin, maxSnapshotIntervalMin)
	st.CloudSyncContent = loadContentPrefs(s)
	st.MqttEnabled = settingBool(s, keyMqttEnabled)
	st.MqttServer = settingString(s, keyMqttServer)
	st.MqttPort = settingIntClamped(s, keyMqttPort, defaultMqttPort, 1, 65535)
	st.MqttUser = settingString(s, keyMqttUser)
	st.MqttTopic = settingString(s, keyMqttTopic)
	st.MqttNotification = settingBoolDefault(s, keyMqttNotification, true)
	st.E2EFingerprint = settingString(s, keyE2EFingerprint)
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
		// 0 is a real value ("no limit", which the hint promises): only a value
		// that is not a number at all keeps the default. parseIntSafe cannot
		// tell the two apart — it answers 0 for both.
		if n, convErr := strconv.Atoi(strings.TrimSpace(v)); convErr == nil && n >= 0 {
			st.MaxHistory = n
		}
	}
	if v, ok, err := s.SettingGet(keySoundEnabled); err == nil && ok {
		st.SoundEnabled = v == "true" || v == "1"
	}
	if v, ok, err := s.SettingGet(keyTheme); err == nil && ok {
		st.Theme = normalizeTheme(v)
	}
	if v, ok, err := s.SettingGet(keySoundPasteEnabled); err == nil && ok {
		st.SoundPasteEnabled = v == "true" || v == "1"
	}
	if v, ok, err := s.SettingGet(keySoundVolume); err == nil && ok && v != "" {
		st.SoundVolume = soundVolumeFromSetting(v)
	}
	if v, ok, err := s.SettingGet(keyEdgeDocking); err == nil && ok {
		st.EdgeDocking = v == "true" || v == "1"
	}
	if v, ok, err := s.SettingGet(keyAutoPaste); err == nil && ok {
		st.AutoPaste = v == "true" || v == "1"
	}
	st.SplitView = boolSetting(s, keySplitView, false)
	st.DeleteAfterPaste = boolSetting(s, keyDeleteAfterPaste, false)
	if v, ok, err := s.SettingGet(keyMoveToTopAfterPaste); err == nil && ok {
		st.MoveToTopAfterPaste = v == "true" || v == "1"
	} else {
		st.MoveToTopAfterPaste = false // fresh install (XClip's CHANGED_DEFAULTS)
	}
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
	// An empty stored value is a real choice (every kind switched off), so the
	// load must not fall back to the defaults: with the guard it did, and the
	// switches came back on after a restart.
	if v, ok, err := s.SettingGet(keyPrivacyKinds); err == nil && ok {
		st.PrivacyKinds = splitCSV(v)
	}
	if v, ok, err := s.SettingGet(keyPrivacyCustomRules); err == nil && ok {
		st.PrivacyCustomRules = splitLines(v)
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
	_ = s.SettingSet(keySettingsTab, st.Tab)
	_ = s.SettingSet(keyTheme, st.Theme)
	_ = s.SettingSet(keyOpenHotkey, st.OpenHotkey)
	_ = s.SettingSet(keySearchHotkey, st.SearchHotkey)
	_ = s.SettingSet(keyAutostart, boolText(st.Autostart))
	_ = s.SettingSet(keyDedup, boolText(st.Dedup))
	_ = s.SettingSet(keyPersistence, boolText(st.Persistence))
	_ = s.SettingSet(keyMaxHistory, itoa(st.MaxHistory))
	_ = s.SettingSet(keyAutoPaste, boolText(st.AutoPaste))
	_ = s.SettingSet(keySplitView, boolText(st.SplitView))
	_ = s.SettingSet(keyDeleteAfterPaste, boolText(st.DeleteAfterPaste))
	_ = s.SettingSet(keyMoveToTopAfterPaste, boolText(st.MoveToTopAfterPaste))
	_ = s.SettingSet(keyClickCopyOnly, boolText(st.ClickCopyOnly))
	_ = s.SettingSet(keyPrivacyProtection, boolText(st.PrivacyProtection))
	_ = s.SettingSet(keyPrivacyKinds, strings.Join(st.PrivacyKinds, ","))
	_ = s.SettingSet(keyPrivacyCustomRules, strings.Join(st.PrivacyCustomRules, "\n"))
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
	_ = s.SettingSet(keySoundEnabled, boolText(st.SoundEnabled))
	_ = s.SettingSet(keySoundPasteEnabled, boolText(st.SoundPasteEnabled))
	_ = s.SettingSet(keySoundVolume, strconv.FormatFloat(st.SoundVolume, 'f', -1, 64))
	_ = s.SettingSet(keyEdgeDocking, boolText(st.EdgeDocking))
	_ = s.SettingSet(keyCloudSyncEnabled, boolText(st.CloudSyncEnabled))
	_ = s.SettingSet(keyCloudSyncURL, st.CloudSyncURL)
	_ = s.SettingSet(keyCloudSyncUser, st.CloudSyncUser)
	_ = s.SettingSet(keyCloudSyncBasePath, st.CloudSyncBasePath)
	_ = s.SettingSet(keyCloudSyncIntervalSec, itoa(st.CloudSyncIntervalSec))
	_ = s.SettingSet(keyCloudSyncSnapshotInterval, itoa(st.CloudSyncSnapshotInterval))
	if data, err := json.Marshal(st.CloudSyncContent); err == nil {
		_ = s.SettingSet(keyCloudSyncContentPrefs, string(data))
	}
	_ = s.SettingSet(keyMqttEnabled, boolText(st.MqttEnabled))
	_ = s.SettingSet(keyMqttServer, st.MqttServer)
	_ = s.SettingSet(keyMqttPort, itoa(st.MqttPort))
	_ = s.SettingSet(keyMqttUser, st.MqttUser)
	_ = s.SettingSet(keyMqttTopic, st.MqttTopic)
	_ = s.SettingSet(keyMqttNotification, boolText(st.MqttNotification))
	_ = s.SettingSet(keyE2EFingerprint, st.E2EFingerprint)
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
	OnSave      func()           // re-register hotkeys, re-translate the UI
	OnAutostart func(bool) error // the app wires app.SetAutostart here
	// Tab is the settings page the strip shows (settingsTab*). Empty means the
	// first one. The strip exists because the settings are one long page: a
	// tab shows one group at a time instead of five viewport heights of column.
	Tab string

	// kindOn holds one switch per privacy kind, seeded from PrivacyKinds:
	// the Switch writes the bound bool, so the widgets need model residence
	// (the review's important #4 — paint-local bools died with the paint).
	// The pointers are addressable (map values are not).
	kindOn map[string]*bool
	// rulesDraft is the custom-rules text area's buffer (one rule per line);
	// the store keeps the split lines.
	rulesDraft  string
	rulesLoaded bool
	// ruleError names the first custom rule that does not compile (the capture
	// path skips it, so a typo must not look like protection).
	ruleError string
	// e2eDraft is the E2E key input's text (the key itself is a secret).
	e2eDraft string
	// e2eError is the last invalid-key message shown under the e2e key field.
	e2eError string
	// confirmE2E is the "replace the live key?" dialog's open state and
	// pendingE2E the key waiting for it: other devices hold the old key and
	// records encrypted with it cannot be read again.
	confirmE2E bool
	pendingE2E string
	// qrRevealed tracks which config-share QR codes the user has revealed
	// (P5): a code carries the password, so it stays hidden until asked for.
	qrRevealed map[string]bool
	// qrCache holds the encoded share codes by payload, so a revealed code is
	// encoded once instead of on every repaint.
	qrCache map[string]*ui.Bitmap
	// soundMuted mirrors SoundVolume <= 0 for the mute switch: the platform
	// sound API takes no volume, so the setting is on (silent) or off.
	soundMuted bool
	muteSeeded bool
	// webdavPassDraft and mqttPassDraft are the password inputs' text; the
	// passwords themselves live in the OS secret store (SaveSecrets).
	webdavPassDraft string
	mqttPassDraft   string
	// e2eKey is the stored encryption key the share code carries: a copy of
	// the secret, read once with the other secrets, so the page's shape does
	// not depend on when the secret store answers.
	e2eKey string
	// pendingSecrets holds password edits by secret-store account until the
	// edit is committed: a half-typed password must not reach the OS secret
	// store, and must not rebuild the sync engine on every keystroke.
	pendingSecrets map[string]string
	// pendingApply is set by a text, number or secret edit the app has to
	// re-apply (hotkeys, network) once the edit is committed.
	pendingApply bool
	// secretsLoaded guards the one-time seed of the drafts from the store.
	secretsLoaded bool
	// recordingHotkey is the hotkey field waiting for a key combination
	// (P5 polish): empty when none is being recorded, otherwise the field's
	// name ("open"/"search"/"sequential"/"plain"). recordHotkey consumes the
	// next key event and writes it into that field.
	recordingHotkey string
	// hotkeyConflict names the field whose new combination clashes with
	// another one, hotkeyConflictWith the field it clashes with, and
	// hotkeyError the last combination the registrar would refuse.
	hotkeyConflict     string
	hotkeyConflictWith string
	hotkeyError        string
	// autostartError is why the last autostart change did not reach the OS.
	autostartError string
	// SyncStatus reports the sync engine's status to the settings page (the
	// app wires App.SyncStatus); nil renders the disabled line.
	SyncStatus func() syncStatusView

	// declared snapshots the toggle values as the last paint declared them,
	// so a click that flips one is detected exactly once (Switch writes the
	// bound value; there is no Changed() on it).
	declared map[string]bool
	// numDrafts holds each numeric field's in-progress text, keyed by label, so
	// a half-typed number survives the repaint (numberSetting), and
	// numberErrors the message shown under a field whose draft is not a number
	// in range.
	numDrafts    map[string]string
	numberErrors map[string]string
	// textDeclared snapshots the text fields' last-seen values, keyed by
	// "text:<label>", so textSetting can report an edit the way the toggles
	// report theirs (declared is a bool map and cannot hold strings).
	textDeclared map[string]string
	// DataDir is shown under the data group's open-folder button.
	DataDir string
	// OpenDataFolder opens the data directory (the app wires app.OpenPath).
	OpenDataFolder func()
	// OpenImport runs the Ditto import (the app wires App.openImport); nil
	// hides the button. ImportReport renders the last import's result.
	OpenImport   func()
	ImportReport func() *imps.Report
	// ExportData/ImportData/PickImportFile drive the XCLIPFR transfer (P5);
	// TransferPasswordDraft is the password field's buffer; TransferReport
	// renders the last transfer's result and its error.
	ExportData            func(password string)
	ImportData            func(path, password string)
	PickImportFile        func(password string)
	TransferPasswordDraft string
	TransferReport        func() *xfer.Report
	TransferWarn          func() string
	// OpenAbout opens the about window (P5); nil hides the button.
	OpenAbout func()
	// ClearHistory empties the history (the app wires App.main.ClearHistory);
	// nil hides the button. ConfirmClear is the confirmation dialog's open
	// state — clearing is destructive, so it asks first (the main window no
	// longer carries the button; it lives here in the data group).
	ClearHistory func() int
	ConfirmClear bool
	// ClearReport is the last clear's result line, shown under the button.
	ClearReport string
}

// NewSettingsModel loads the settings for a page. The declared snapshots start
// at the loaded values, so opening the page fires nothing; only a click flips.
func NewSettingsModel(s *store.Store, settings *Settings) *SettingsModel {
	m := &SettingsModel{
		Store: settings, backend: s,
		Tab:    settingsTabOf(settings.Tab),
		kindOn: map[string]*bool{},
		declared: map[string]bool{
			"autostart": settings.Autostart, "dedup": settings.Dedup, "persistence": settings.Persistence,
			"deleteAfterPaste": settings.DeleteAfterPaste, "moveToTop": settings.MoveToTopAfterPaste,
			"clickCopyOnly": settings.ClickCopyOnly, "privacy": settings.PrivacyProtection,
			"sequential": settings.SequentialMode, "arrowKey": settings.ArrowKeySelection,
			"captureFiles": settings.CaptureFiles, "captureRich": settings.CaptureRichText,
			"cloudSyncEnabled": settings.CloudSyncEnabled, "mqttEnabled": settings.MqttEnabled,
			"mqttNotification": settings.MqttNotification, "splitView": settings.SplitView,
			"autoPaste": settings.AutoPaste,
			"syncText":  settings.CloudSyncContent.Text, "syncImage": settings.CloudSyncContent.Image,
			"syncFile":     settings.CloudSyncContent.FilePath,
			"soundEnabled": settings.SoundEnabled, "soundPaste": settings.SoundPasteEnabled,
			"edgeDocking": settings.EdgeDocking,
		},
	}
	for _, k := range settings.PrivacyKinds {
		on := true
		m.kindOn[k] = &on
	}
	return m
}

// Rebase re-reads every control's state from m.Store after the app swapped in
// a reloaded Settings (App.onSettingsSaved). Without it the model keeps the
// switch states it seeded at construction, so a value changed elsewhere — or
// by the save itself — shows the old one the next time the window opens, and
// writing that stale state back undo­es the change (the reported "I turned
// 手机号 off and it came back after a restart").
//
// The in-progress text and number buffers are KEPT: the app rebases after the
// model's own save, and dropping them yanked a half-typed number back to its
// clamped value and ate the newline that starts a second custom rule.
// ResetBuffers drops them when the settings were replaced from outside.
func (m *SettingsModel) Rebase() { m.rebase(false) }

// ResetBuffers drops the in-progress text and number buffers, and everything
// else that belongs to the settings being replaced, so the next paint re-seeds
// them from m.Store ("restore defaults" replaces the settings behind the
// model's back, and a surviving draft would write the old value back).
func (m *SettingsModel) ResetBuffers() { m.rebase(true) }

func (m *SettingsModel) rebase(dropBuffers bool) {
	st := m.Store
	if st == nil {
		return
	}
	for name, field := range map[string]*bool{
		"autostart": &st.Autostart, "dedup": &st.Dedup, "persistence": &st.Persistence,
		"deleteAfterPaste": &st.DeleteAfterPaste, "moveToTop": &st.MoveToTopAfterPaste,
		"clickCopyOnly": &st.ClickCopyOnly, "privacy": &st.PrivacyProtection,
		"sequential": &st.SequentialMode, "arrowKey": &st.ArrowKeySelection,
		"captureFiles": &st.CaptureFiles, "captureRich": &st.CaptureRichText,
		"cloudSyncEnabled": &st.CloudSyncEnabled, "mqttEnabled": &st.MqttEnabled,
		"mqttNotification": &st.MqttNotification, "splitView": &st.SplitView,
		"autoPaste": &st.AutoPaste, "soundEnabled": &st.SoundEnabled,
		"soundPaste": &st.SoundPasteEnabled, "edgeDocking": &st.EdgeDocking,
	} {
		if m.declared == nil {
			m.declared = map[string]bool{}
		}
		m.declared[name] = *field
	}
	// The privacy kinds: one bool per kind, seeded from the list.
	m.kindOn = map[string]*bool{}
	for _, k := range st.PrivacyKinds {
		on := true
		m.kindOn[k] = &on
	}
	// A kind:* snapshot from before the rebase belongs to the previous list:
	// keeping it replayed the same edit as a phantom change on the next paint.
	for name := range m.declared {
		if strings.HasPrefix(name, "kind:") {
			delete(m.declared, name)
		}
	}
	// Content prefs ride their own keys.
	if m.declared != nil {
		m.declared["syncText"] = st.CloudSyncContent.Text
		m.declared["syncImage"] = st.CloudSyncContent.Image
		m.declared["syncFile"] = st.CloudSyncContent.FilePath
	}
	// The mute switch mirrors the stored volume, and the strip shows the page
	// the store names.
	m.muteSeeded = false
	m.Tab = settingsTabOf(st.Tab)
	// Text/number drafts and the custom-rules buffer follow the store too.
	if dropBuffers || !m.rulesLoaded {
		m.rulesDraft = strings.Join(st.PrivacyCustomRules, "\n")
		m.rulesLoaded = true
	}
	if dropBuffers {
		m.numDrafts = nil
		m.numberErrors = nil
		m.ruleError = ""
		// The secrets, the revealed codes and the recording state belong to the
		// settings that were just replaced: "restore defaults" deletes the
		// stored passwords, and a surviving draft would show (and re-save, or
		// encode into a share code) a password that no longer exists.
		m.secretsLoaded = false
		m.webdavPassDraft, m.mqttPassDraft, m.e2eDraft = "", "", ""
		m.pendingSecrets = nil
		m.pendingApply = false
		m.qrRevealed = nil
		m.qrCache = nil
		m.recordingHotkey = ""
		m.hotkeyConflict, m.hotkeyConflictWith, m.hotkeyError = "", "", ""
		m.e2eError, m.autostartError = "", ""
		m.confirmE2E, m.pendingE2E = false, ""
		m.ClearReport = ""
		m.TransferPasswordDraft = ""
	}
	m.textDeclared = nil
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

// Page declares the settings window. The settings are seven pages of one
// scrolling column (~4200px, five viewport heights at the window's 720), so
// they are tabbed instead: every page shows on its own and fits the window.
//
// The whole tab strip, its pane and the modals are declared inside the column
// that holds `changed`: a click on a tab flips the tab, which makes the strip
// the last control to change, so the flush below is what saves the settings the
// rest of the page just edited.
func (m *SettingsModel) Page(c ui.C) {
	ui.Scroll(c).Fill().Children(func() {
		// The column is capped and centred: on a wide window the fields would
		// otherwise stretch across the whole width and the label/control
		// pairing would fall apart.
		ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(760).Pad(24).Gap(16).Children(func() {
				changed := false

				ui.Text(c, i18n.T("settings")).FontSize(20).Bold()

				// ---- The tab strip (declared first, flushed last) ----
				if m.Tab == "" {
					m.Tab = settingsTabGeneral
				}
				previous := m.Tab
				box := ui.Tabs(c, &m.Tab, settingsTabs(), settingsTabLabel)
				if box.Changed() {
					// A tab the user cannot reach (one of its buttons is unwired)
					// would leave those settings unreachable; go back to the last
					// page that has something to show.
					if !settingsTabReachable(m, m.Tab) {
						m.Tab = previous
					}
					// The page the user is on is a setting: remember it.
					m.Store.Tab = m.Tab
				}
				switch m.Tab {
				case settingsTabGeneral:
					m.generalTab(c)
				case settingsTabClipboard:
					m.clipboardTab(c)
				case settingsTabPaste:
					m.pasteTab(c)
				case settingsTabPrivacy:
					m.privacyTab(c)
				case settingsTabShortcuts:
					m.shortcutsTab(c)
				case settingsTabSync:
					if m.syncGroup(c) {
						changed = true
					}
				case settingsTabData:
					m.dataTab(c)
				}
				if box.Changed() {
					changed = true
				}

				if changed {
					// Another control changed: the fields the user was still typing
					// in are committed with it.
					m.flushSecrets()
					m.persist()
				}
			})
		})
	})

	// Clear-history confirmation: clearing is destructive, so it asks first and
	// reports how many entries went.
	ui.Modal(c, &m.ConfirmClear, i18n.T("clear_confirm_title"), ui.ModalSpec{}, func() {
		ui.Paragraph(c, i18n.T("clear_confirm_message"), 3)
	}, func() {
		if ui.Button(c, i18n.T("cancel")).Ghost().Clicked() {
			m.ConfirmClear = false
		}
		if ui.Button(c, i18n.T("clear_confirm_action")).Destructive().Clicked() {
			m.ConfirmClear = false
			removed := 0
			if m.ClearHistory != nil {
				removed = m.ClearHistory()
			}
			if removed > 0 {
				m.ClearReport = strings.ReplaceAll(i18n.T("clear_history_done"), "{n}", itoa(removed))
			} else {
				m.ClearReport = i18n.T("clear_history_none")
			}
		}
	})
	// Replacing the E2E key cannot be undone: every device that holds the old
	// key has to scan the new code again.
	ui.Modal(c, &m.confirmE2E, i18n.T("e2e_replace_title"), ui.ModalSpec{}, func() {
		ui.Paragraph(c, i18n.T("e2e_replace_message"), 3)
	}, func() {
		if ui.Button(c, i18n.T("cancel")).Ghost().Clicked() {
			m.confirmE2E = false
		}
		if ui.Button(c, i18n.T("e2e_replace_action")).Destructive().Clicked() {
			m.confirmE2E = false
			m.applyE2E(m.pendingE2E)
		}
	})
}

// generalTab is the 常规 page: the interface language, the theme, the window's
// own layout, autostart and edge docking.
func (m *SettingsModel) generalTab(c ui.C) {
	changed := false
	sectionHeader(c, i18n.T("general_settings"))
	langs := []string{"zh", "en", "tw"}
	lang := m.Store.Language
	fieldRow(c, i18n.T("language"), i18n.T("language_hint"), func() {
		box := ui.Select(c, &lang, langs, languageLabel, ui.WithID(gfx.IDFromBits(uint64(1)<<32|900)))
		if _, ok := box.Picked(); ok && lang != m.Store.Language {
			m.Store.Language = lang
			i18n.Set(i18n.Locale(lang))
			m.Store.Save(m.backend)
			if m.OnSave != nil {
				m.OnSave()
			}
		}
	})
	themes := []string{"auto", "light", "dark"}
	themeMode := m.Store.Theme
	fieldRow(c, i18n.T("theme"), i18n.T("theme_hint"), func() {
		tbox := ui.Select(c, &themeMode, themes, themeLabel, ui.WithID(gfx.IDFromBits(uint64(1)<<32|901)))
		if _, ok := tbox.Picked(); ok && themeMode != m.Store.Theme {
			m.Store.Theme = themeMode
			m.Store.Save(m.backend)
			if m.OnSave != nil {
				m.OnSave()
			}
		}
	})
	// The detail pane beside the list had no control at all, so the
	// whole pane was unreachable.
	if m.toggle("splitView", &m.Store.SplitView, nil) {
		changed = true
	}
	switchRow(c, &m.Store.SplitView, i18n.T("split_view"), i18n.T("split_view_hint"))
	autostartChanged := false
	m.toggle("autostart", &m.Store.Autostart, func() {
		if m.OnAutostart == nil {
			autostartChanged = true
			return
		}
		if err := m.OnAutostart(m.Store.Autostart); err != nil {
			// The OS refused: put the switch back the way the OS still
			// has it and say why, instead of showing a state that will
			// not survive a restart.
			m.autostartError = i18n.T("autostart_failed") + err.Error()
			m.Store.Autostart = !m.Store.Autostart
			m.declared["autostart"] = m.Store.Autostart
			m.saveOnly()
			return
		}
		m.autostartError = ""
		autostartChanged = true
	})
	if autostartChanged {
		changed = true
	}
	switchRow(c, &m.Store.Autostart, i18n.T("autostart"), i18n.T("autostart_hint"))
	if m.autostartError != "" {
		ui.Text(c, m.autostartError).Muted().FontSize(11)
	}
	if m.toggle("edgeDocking", &m.Store.EdgeDocking, nil) {
		changed = true
	}
	switchRow(c, &m.Store.EdgeDocking, i18n.T("edge_docking"), i18n.T("edge_docking_hint"))

	if changed {
		// A control on this page changed: the fields the user was still
		// typing in are committed with it.
		m.flushSecrets()
		m.persist()
	}
}

// clipboardTab is the 剪贴板 page: what is kept, what is captured and the sounds.
func (m *SettingsModel) clipboardTab(c ui.C) {
	changed := false
	// ---- Clipboard ----
	sectionHeader(c, i18n.T("clipboard_settings"))
	if m.toggle("dedup", &m.Store.Dedup, nil) {
		changed = true
	}
	switchRow(c, &m.Store.Dedup, i18n.T("merge_duplicates"), i18n.T("merge_duplicates_hint"))
	if m.toggle("persistence", &m.Store.Persistence, nil) {
		changed = true
	}
	switchRow(c, &m.Store.Persistence, i18n.T("persistent_storage"), i18n.T("persistent_storage_hint"))
	// The history cap: it was stored and reset but had no control, so a
	// user could not see or change how much history is kept.
	m.numberSetting(c, &m.Store.MaxHistory, i18n.T("max_history"), 0, 100000, i18n.T("max_history_hint"))
	if m.toggle("captureFiles", &m.Store.CaptureFiles, nil) {
		changed = true
	}
	switchRow(c, &m.Store.CaptureFiles, i18n.T("capture_files"), i18n.T("capture_files_hint"))
	if m.toggle("captureRich", &m.Store.CaptureRichText, nil) {
		changed = true
	}
	switchRow(c, &m.Store.CaptureRichText, i18n.T("capture_rich_text"), i18n.T("capture_rich_text_hint"))
	if m.toggle("autoPaste", &m.Store.AutoPaste, nil) {
		changed = true
	}
	switchRow(c, &m.Store.AutoPaste, i18n.T("auto_paste"), i18n.T("auto_paste_hint"))
	if m.toggle("soundEnabled", &m.Store.SoundEnabled, nil) {
		changed = true
	}
	switchRow(c, &m.Store.SoundEnabled, i18n.T("sound_effects"), i18n.T("sound_effects_hint"))
	if m.toggle("soundPaste", &m.Store.SoundPasteEnabled, nil) {
		changed = true
	}
	switchRow(c, &m.Store.SoundPasteEnabled, i18n.T("paste_sound"), i18n.T("paste_sound_hint"))
	if m.soundMuteRow(c) {
		changed = true
	}

	if changed {
		// A control on this page changed: the fields the user was still
		// typing in are committed with it.
		m.flushSecrets()
		m.persist()
	}
}

// pasteTab is the 粘贴 page: what pasting does to the record.
func (m *SettingsModel) pasteTab(c ui.C) {
	changed := false
	// ---- Paste policies ----
	sectionHeader(c, i18n.T("settings_section_paste"))
	if m.toggle("deleteAfterPaste", &m.Store.DeleteAfterPaste, nil) {
		changed = true
	}
	switchRow(c, &m.Store.DeleteAfterPaste, i18n.T("delete_after_paste"), i18n.T("delete_after_paste_hint"))
	if m.toggle("moveToTop", &m.Store.MoveToTopAfterPaste, nil) {
		changed = true
	}
	switchRow(c, &m.Store.MoveToTopAfterPaste, i18n.T("move_to_top_after_paste"), i18n.T("move_to_top_after_paste_hint"))
	if m.toggle("clickCopyOnly", &m.Store.ClickCopyOnly, nil) {
		changed = true
	}
	switchRow(c, &m.Store.ClickCopyOnly, i18n.T("click_copy_only"), i18n.T("click_copy_only_hint"))
	if m.toggle("arrowKey", &m.Store.ArrowKeySelection, nil) {
		changed = true
	}
	switchRow(c, &m.Store.ArrowKeySelection, i18n.T("arrow_key_selection"), i18n.T("arrow_key_selection_hint"))

	if changed {
		// A control on this page changed: the fields the user was still
		// typing in are committed with it.
		m.flushSecrets()
		m.persist()
	}
}

// privacyTab is the 隐私 page: the sensitive-content switch, its kinds and rules.
func (m *SettingsModel) privacyTab(c ui.C) {
	changed := false
	// ---- Privacy ----
	sectionHeader(c, i18n.T("settings_section_privacy"))
	if m.toggle("privacy", &m.Store.PrivacyProtection, nil) {
		changed = true
	}
	switchRow(c, &m.Store.PrivacyProtection, i18n.T("privacy_protection"), i18n.T("privacy_protection_hint"))
	// With the master switch off, the type switches and the rules box do
	// nothing: leaving them live read as "this is applying", so they go
	// inert and dimmed until it is on again.
	privacyOn := m.Store.PrivacyProtection
	if m.kindsRow(c, privacyOn) {
		changed = true
	}
	fieldRow(c, i18n.T("privacy_protection_custom_rules"), "", func() {
		m.customRulesRow(c, privacyOn)
	})

	if changed {
		// A control on this page changed: the fields the user was still
		// typing in are committed with it.
		m.flushSecrets()
		m.persist()
	}
}

// shortcutsTab is the 快捷键 page: the hotkeys, sequential paste and quick paste.
func (m *SettingsModel) shortcutsTab(c ui.C) {
	changed := false
	// ---- Shortcuts (editable) ----
	sectionHeader(c, i18n.T("settings_section_shortcuts"))
	ui.Text(c, i18n.T("hotkey_click_hint")).Muted().FontSize(12)
	// Sequential paste had a hotkey row but no switch: the mode could
	// only be turned on by editing the database.
	if m.toggle("sequential", &m.Store.SequentialMode, nil) {
		changed = true
	}
	switchRow(c, &m.Store.SequentialMode, i18n.T("sequential_paste_mode"),
		strings.ReplaceAll(i18n.T("sequential_paste_hint"), "{hotkey}", m.Store.SequentialHotkey))
	m.hotkeyRow(c, "open")
	m.hotkeyRow(c, "search")
	m.hotkeyRow(c, "sequential")
	m.hotkeyRow(c, "plain")
	// The quick-paste modifier was only displayed, never settable.
	mods := []string{"disabled", "ctrl", "alt", "shift", "win"}
	mod := m.Store.QuickPasteModifier
	fieldRow(c, i18n.T("quick_paste_modifier"), i18n.T("quick_paste_modifier_hint"), func() {
		box := ui.Select(c, &mod, mods, quickPasteModifierLabel, ui.WithID(gfx.IDFromBits(uint64(1)<<32|902)))
		if _, ok := box.Picked(); ok && mod != m.Store.QuickPasteModifier {
			m.Store.QuickPasteModifier = mod
			changed = true
		}
	})

	if changed {
		// A control on this page changed: the fields the user was still
		// typing in are committed with it.
		m.flushSecrets()
		m.persist()
	}
}

// dataTab is the 数据 page: the data group and the about window's button.
func (m *SettingsModel) dataTab(c ui.C) {
	changed := false
	// ---- Data ----
	sectionHeader(c, i18n.T("data_management"))
	// Handlers that block or open a native window (a shell folder, a
	// file picker, the about window) run after the paint: a native
	// window pumps messages, and a nested repaint during declaration
	// re-runs the click and ends the frame under this paint.
	ui.Row(c).Gap(8).Children(func() {
		if m.OpenDataFolder != nil && ui.Button(c, i18n.T("open_data_folder")).Outline().Clicked() {
			c.After(m.OpenDataFolder)
		}
		if m.OpenImport != nil && ui.Button(c, i18n.T("third_party_import")).Outline().Clicked() {
			c.After(m.OpenImport)
		}
	})
	if m.DataDir != "" {
		ui.Text(c, m.DataDir).Muted().FontSize(11)
	}
	if m.ImportReport != nil {
		if rep := m.ImportReport(); rep != nil {
			reportLines(c, importReportLine(rep))
		}
	}
	// XCLIPFR transfer (export/import between devices or copies).
	m.secretSetting(c, &m.TransferPasswordDraft, i18n.T("secure_transfer_password"),
		i18n.T("secure_transfer_password_placeholder"), "", i18n.T("secure_transfer_password_hint"))
	ui.Row(c).Gap(8).Children(func() {
		if m.ExportData != nil && ui.Button(c, i18n.T("export_data")).Outline().Clicked() {
			password := m.TransferPasswordDraft
			c.After(func() { m.ExportData(password) })
		}
		if m.PickImportFile != nil && ui.Button(c, i18n.T("import_data")).Outline().Clicked() {
			password := m.TransferPasswordDraft
			c.After(func() { m.PickImportFile(password) })
		}
	})
	if m.TransferReport != nil {
		if rep := m.TransferReport(); rep != nil {
			reportLines(c, transferReportLine(rep))
		}
		if m.TransferWarn != nil {
			if w := m.TransferWarn(); w != "" {
				reportLines(c, w)
			}
		}
	}
	// Clear the history. Destructive, so it confirms; the count of what
	// went is reported under the button.
	if m.ClearHistory != nil {
		clearBox := ui.Button(c, i18n.T("clear_history")).Outline().Destructive()
		clearBox.Tooltip(i18n.T("clear_history_hint"))
		if clearBox.Clicked() {
			m.ConfirmClear = true
		}
		if m.ClearReport != "" {
			ui.Text(c, m.ClearReport).Muted().FontSize(12)
		}
	}

	// ---- About ----
	sectionHeader(c, i18n.T("settings_about"))
	if m.OpenAbout != nil && ui.Button(c, i18n.T("settings_about")).Outline().Clicked() {
		c.After(m.OpenAbout)
	}

	if changed {
		// A control on this page changed: the fields the user was still
		// typing in are committed with it.
		m.flushSecrets()
		m.persist()
	}
}

// The seven settings pages.
const (
	settingsTabGeneral   = "general"
	settingsTabClipboard = "clipboard"
	settingsTabPaste     = "paste"
	settingsTabPrivacy   = "privacy"
	settingsTabShortcuts = "shortcuts"
	settingsTabSync      = "sync"
	settingsTabData      = "data"
)

// settingsTabs lists the seven settings pages in strip order.
func settingsTabs() []string {
	return []string{
		settingsTabGeneral, settingsTabClipboard, settingsTabPaste,
		settingsTabPrivacy, settingsTabShortcuts, settingsTabSync,
		settingsTabData,
	}
}

// settingsTabOf maps a stored page id to one of the seven pages: a value this
// build does not know (an older library, a hand-edited row) opens the first.
func settingsTabOf(v string) string {
	for _, tab := range settingsTabs() {
		if v == tab {
			return tab
		}
	}
	return settingsTabGeneral
}

// settingsTabLabel names a page on the strip.
func settingsTabLabel(tab string) string {
	switch tab {
	case settingsTabGeneral:
		return i18n.T("general_settings")
	case settingsTabClipboard:
		return i18n.T("clipboard_settings")
	case settingsTabPaste:
		return i18n.T("settings_section_paste")
	case settingsTabPrivacy:
		return i18n.T("settings_section_privacy")
	case settingsTabShortcuts:
		return i18n.T("settings_section_shortcuts")
	case settingsTabSync:
		return i18n.T("sync_settings_group")
	case settingsTabData:
		return i18n.T("data_management")
	}
	return tab
}

// settingsTabReachable reports whether a page has something to show: the
// data page's buttons are all optional, so an unwired build would otherwise
// offer an empty page.
func settingsTabReachable(m *SettingsModel, tab string) bool {
	if tab == settingsTabData {
		return m.OpenDataFolder != nil || m.OpenImport != nil || m.OpenAbout != nil || m.ClearHistory != nil
	}
	return true
}

// soundMuteRow is the mute switch. The platform sound API takes no volume, so
// the 0–100 field it replaces never changed anything audible: the setting is
// on (silent) or off (the normal system sound).
func (m *SettingsModel) soundMuteRow(c ui.C) bool {
	if !m.muteSeeded {
		m.soundMuted = m.Store.SoundVolume <= 0
		m.declared["soundMute"] = m.soundMuted
		m.muteSeeded = true
	}
	changed := false
	if m.toggle("soundMute", &m.soundMuted, func() {
		if m.soundMuted {
			m.Store.SoundVolume = 0
		} else {
			m.Store.SoundVolume = 1
		}
	}) {
		changed = true
	}
	switchRow(c, &m.soundMuted, i18n.T("sound_mute"), i18n.T("sound_mute_hint"))
	return changed
}

// importReportLine renders the Ditto import's outcome (XClip's
// third_party_import_result, the {source}/{scanned}/{imported}/{duplicates}/
// {unsupported}/{failed} placeholders filled).
func importReportLine(rep *imps.Report) string {
	line := i18n.T("third_party_import_result")
	line = strings.ReplaceAll(line, "{source}", rep.Source)
	line = strings.ReplaceAll(line, "{scanned}", itoa(rep.Scanned))
	line = strings.ReplaceAll(line, "{imported}", itoa(rep.Imported))
	line = strings.ReplaceAll(line, "{duplicates}", itoa(rep.Duplicates))
	line = strings.ReplaceAll(line, "{unsupported}", itoa(rep.Unsupported))
	line = strings.ReplaceAll(line, "{failed}", itoa(rep.Failed))
	for _, w := range rep.Warnings {
		line += "\n" + i18n.T("import_report_warning") + " " + w
	}
	return line
}

// transferReportLine renders the XCLIPFR transfer's outcome, in the wording of
// the direction it ran in (an import reported as an export read as if the
// library had just been written out).
func transferReportLine(rep *xfer.Report) string {
	key := "secure_transfer_success_export"
	if rep.Import {
		key = "secure_transfer_success_import"
	}
	line := i18n.T(key)
	line = strings.ReplaceAll(line, "{n}", itoa(rep.Transferred))
	line = strings.ReplaceAll(line, "{x}", itoa(rep.Excluded))
	return line
}

// reportLines paints a multi-line report one line at a time: ui.Text folds
// newlines into a single line, which turned the import and transfer reports
// into one run-on line that overflowed a narrow window.
func reportLines(c ui.C, text string) {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		ui.Text(c, line).Muted().FontSize(12)
	}
}

// fieldLabelWidth is the width of the label column of a field row; the control
// takes the rest.
const fieldLabelWidth = 168

// switchRow is a labelled switch with an optional tooltip: the label sits on
// the left and the switch on the right, so every row on the page starts at the
// same left edge. The switch keeps its own identity (the one its bound value
// gives it) and takes the label as its accessible name.
func switchRow(c ui.C, value *bool, label, hint string) ui.Box {
	var sw ui.Box
	ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
		ui.Text(c, label).Grow(1)
		sw = ui.Switch(c, value, "").Label(label)
		if hint != "" {
			sw.Tooltip(hint)
		}
	})
	return sw
}

// fieldRow is a labelled control with an optional hint line under it. The
// label is painted because a TextField's own label is only an accessible name,
// and the hint is a line because a field's tooltip never reaches the pointer.
func fieldRow(c ui.C, label, hint string, declare func()) {
	ui.Row(c).FillWidth().Gap(12).Items(ui.Start).Children(func() {
		ui.Text(c, label).Width(fieldLabelWidth).Muted()
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			declare()
			if hint != "" {
				ui.Text(c, hint).Muted().FontSize(11)
			}
		})
	})
}

// sectionHeader is one settings section's heading: a little air above it, the
// title and a hairline divider under it, so the long scrolling page reads as
// distinct groups instead of one undifferentiated column of bold lines.
func sectionHeader(c ui.C, title string) {
	ui.Spacer(c).Height(8)
	ui.Text(c, title).FontSize(16).Bold()
	ui.Divider(c)
}

// kindsRow declares the privacy kinds as a grid of switches (the six kinds
// XClip knows, plus any other kind the store holds so it can be turned off),
// each with its hint. Inert while the master switch is off.
func (m *SettingsModel) kindsRow(c ui.C, enabled bool) bool {
	kinds := []struct{ key, label string }{
		{"url", i18n.T("privacy_kind_url")},
		{"phone", i18n.T("privacy_kind_phone")},
		{"idcard", i18n.T("privacy_kind_idcard")},
		{"email", i18n.T("privacy_kind_email")},
		{"secret", i18n.T("privacy_kind_secret")},
		{"password", i18n.T("privacy_kind_password")},
	}
	known := map[string]bool{}
	for _, kind := range kinds {
		known[kind.key] = true
	}
	// A kind the store holds that is not one of the six (an older library, a
	// hand-edited row) used to be invisible and impossible to switch off.
	for _, k := range m.Store.PrivacyKinds {
		if !known[k] {
			kinds = append(kinds, struct{ key, label string }{k, k})
			known[k] = true
		}
	}
	if m.kindOn == nil {
		m.kindOn = map[string]*bool{}
	}
	changed := false
	ui.Grid(c, 180).Gap(8).Children(func() {
		for _, kind := range kinds {
			// The Switch writes its bound bool at page END (settle), so this
			// paint binds a model-resident bool and the NEXT paint compares it
			// against the declared snapshot — the m.toggle pattern.
			bound, ok := m.kindOn[kind.key]
			if !ok {
				on := false
				bound = &on
				m.kindOn[kind.key] = bound
			}
			hint := ""
			if len(kind.key) > 0 && kind.label != kind.key {
				// The keys are privacy_kind_<key>_hint; building "<key>_hint" looked the
				// key up missing and rendered the literal "url_hint" as the tooltip.
				hint = i18n.T("privacy_kind_" + kind.key + "_hint")
			}
			sw := switchRow(c, bound, kind.label, hint)
			if !enabled {
				sw.Disabled(true)
			}
			declaredKey := "kind:" + kind.key
			if prev, seen := m.declared[declaredKey]; seen && prev != *bound {
				m.setKind(kind.key, *bound)
				changed = true
			}
			m.declared[declaredKey] = *bound
		}
	})
	return changed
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

// customRulesRow declares the custom regex rules as a text area (one per
// line). The buffer lives on the model (the review's important #5: a
// paint-local string died with the paint and never persisted); the store
// keeps the newline-joined text, as XClip does (rules.lines()). A rule that
// does not compile is named here, because the capture path skips it silently.
func (m *SettingsModel) customRulesRow(c ui.C, enabled bool) {
	if !m.rulesLoaded {
		m.rulesDraft = strings.Join(m.Store.PrivacyCustomRules, "\n")
		m.rulesLoaded = true
	}
	// Height: a TextArea is one row tall by default, which clipped the 示例
	// placeholder. Size it for the placeholder's three lines (示例： + two rule
	// examples) plus the field's padding — enough to read, not so much that the
	// box dwarfs the toggles above it.
	rules := ui.TextArea(c, &m.rulesDraft, i18n.T("privacy_protection_custom_rules"),
		i18n.T("privacy_protection_custom_rules_placeholder")).Height(84)
	if !enabled {
		// Inert while the master switch is off, like the type switches above.
		rules.Disabled(true)
	}
	// Compare the NORMALISED draft: a trailing newline or a blank line made the
	// raw text differ from the stored join for ever, so every repaint looked
	// like an edit and re-applied the whole settings.
	lines := splitLines(m.rulesDraft)
	if strings.Join(lines, "\n") != strings.Join(m.Store.PrivacyCustomRules, "\n") {
		m.Store.PrivacyCustomRules = lines
		m.saveOnly()
		m.pendingApply = true
	}
	m.ruleError = ""
	for i, rule := range lines {
		if _, err := regexp.Compile(rule); err != nil {
			m.ruleError = strings.ReplaceAll(strings.ReplaceAll(i18n.T("privacy_rule_invalid"), "{n}", itoa(i+1)), "{rule}", rule)
			break
		}
	}
	if m.ruleError != "" {
		ui.Text(c, m.ruleError).Muted().FontSize(11)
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

// hotkeyFields maps a field name to its store pointer and display label.
func (m *SettingsModel) hotkeyField(name string) (*string, string) {
	switch name {
	case "open":
		return &m.Store.OpenHotkey, i18n.T("global_hotkey")
	case "search":
		return &m.Store.SearchHotkey, i18n.T("search_hotkey_label")
	case "sequential":
		return &m.Store.SequentialHotkey, i18n.T("sequential_paste_hotkey_label")
	case "plain":
		return &m.Store.PlainPasteHotkey, i18n.T("plain_paste_hotkey_label")
	}
	return nil, ""
}

// hotkeyTaken reports the label of the field that already uses combo (a
// "Alt+C" string) other than skip, and whether there is one. The comparison
// ignores modifier order, and the quick-paste digits count as shortcuts too.
func (m *SettingsModel) hotkeyTaken(combo, skip string) (string, bool) {
	norm := normalizeCombo(combo)
	if norm == "" {
		return "", false
	}
	for _, name := range []string{"open", "search", "sequential", "plain"} {
		if name == skip {
			continue
		}
		field, label := m.hotkeyField(name)
		if field != nil && normalizeCombo(*field) == norm {
			return label, true
		}
	}
	// The quick-paste digits are global shortcuts as well: modifier + 1-9/0.
	parts := strings.Split(norm, "+")
	if len(parts) == 2 && len(parts[1]) == 1 && parts[1][0] >= '0' && parts[1][0] <= '9' &&
		strings.EqualFold(parts[0], quickPasteModifierPrefix(m.Store.QuickPasteModifier)) {
		return i18n.T("quick_paste_modifier"), true
	}
	return "", false
}

// normalizeCombo is a hotkey string in one comparable form: upper case with
// the modifiers sorted, so "Alt+Ctrl+C" and "Ctrl+Alt+C" are the same shortcut.
func normalizeCombo(s string) string {
	parts := strings.Split(strings.ToUpper(strings.TrimSpace(s)), "+")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return ""
	}
	key := parts[len(parts)-1]
	mods := append([]string{}, parts[:len(parts)-1]...)
	sort.Strings(mods)
	return strings.Join(append(mods, key), "+")
}

// hotkeySupported reports whether the registrar accepts combo: at least one
// modifier plus a letter, a digit, F1–F24 (Windows reserves F12 for the
// debugger) or Space/Enter/Escape/Tab. A combination it would refuse is not
// stored, so a row cannot show a shortcut that never registers.
func hotkeySupported(combo string) bool {
	parts := strings.Split(combo, "+")
	if len(parts) < 2 {
		return false
	}
	key := strings.ToUpper(parts[len(parts)-1])
	if len(key) == 1 && (key[0] >= 'A' && key[0] <= 'Z' || key[0] >= '0' && key[0] <= '9') {
		return true
	}
	if strings.HasPrefix(key, "F") {
		n, err := strconv.Atoi(key[1:])
		return err == nil && n >= 1 && n <= 24 && n != 12
	}
	switch key {
	case "SPACE", "ENTER", "ESCAPE", "TAB":
		return true
	}
	return false
}

// keyEventToHotkey maps a key event to a "Mod+Key" hotkey string, the form the
// store and parseHotkey use. A lone modifier or an unknown key gives "".
//
// Printable keys arrive through the window's OnShortcut (OnKey carries only
// named keys on Windows) with the layout-independent character of the virtual
// key in Text, so a combination is the same whatever keyboard layout or input
// method is active.
func keyEventToHotkey(e gfx.KeyEvent) string {
	// A printable key carries its character in Text (the driver leaves Key at
	// KeyUnknown for it); named keys carry the Key. Either can start a combo.
	var key string
	switch {
	case e.Key == gfx.KeySpace:
		key = "Space"
	case e.Key == gfx.KeyEnter:
		key = "Enter"
	case e.Key == gfx.KeyEscape:
		key = "Escape"
	case e.Key == gfx.KeyTab:
		key = "Tab"
	case e.Key >= gfx.KeyF1 && e.Key <= gfx.KeyF12:
		key = "F" + itoa(int(e.Key-gfx.KeyF1)+1)
	case len([]rune(e.Text)) == 1 && e.Text[0] < 0x80:
		key = strings.ToUpper(e.Text)
	case e.Key != gfx.KeyUnknown:
		return ""
	default:
		return ""
	}
	if key == "" {
		return ""
	}
	var parts []string
	if e.Modifiers&gfx.ModifierControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if e.Modifiers&gfx.ModifierAlt != 0 {
		parts = append(parts, "Alt")
	}
	if e.Modifiers&gfx.ModifierShift != 0 {
		parts = append(parts, "Shift")
	}
	if e.Modifiers&gfx.ModifierMeta != 0 {
		parts = append(parts, "Super")
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

// recordHotkey consumes one key event into the recording field. Escape cancels
// and Backspace clears the field; a combination with no modifier, one the
// registrar would refuse, or one another field already uses is not stored and
// says why. On success the field is written, persisted and OnSave fires (the
// app re-registers the hotkeys).
func (m *SettingsModel) recordHotkey(e gfx.KeyEvent) bool {
	if m.recordingHotkey == "" {
		return false
	}
	if e.Release {
		return true // the release of the key that completed the combination
	}
	if e.Key == gfx.KeyEscape {
		m.recordingHotkey = ""
		m.hotkeyError = ""
		return true
	}
	if e.Key == gfx.KeyBackspace {
		if f, _ := m.hotkeyField(m.recordingHotkey); f != nil {
			*f = ""
			m.recordingHotkey = ""
			m.hotkeyConflict, m.hotkeyConflictWith, m.hotkeyError = "", "", ""
			m.persist()
		}
		return true
	}
	combo := keyEventToHotkey(e)
	if combo == "" {
		return true // consumed, nothing recorded (an unknown key or a lone modifier)
	}
	if !hotkeySupported(combo) {
		m.hotkeyError = combo
		return true
	}
	if other, taken := m.hotkeyTaken(combo, m.recordingHotkey); taken {
		m.hotkeyConflict = m.recordingHotkey
		m.hotkeyConflictWith = other
		m.hotkeyError = ""
		m.recordingHotkey = ""
		return true
	}
	f, _ := m.hotkeyField(m.recordingHotkey)
	if f == nil {
		m.recordingHotkey = ""
		return true
	}
	*f = combo
	m.hotkeyConflict, m.hotkeyConflictWith, m.hotkeyError = "", "", ""
	m.recordingHotkey = ""
	m.persist()
	return true
}

// hotkeyRow is one editable hotkey line: its label, the current combination
// and a record button on one row, with the recording hint, the clash and the
// "would not register" message under it. Clicking record starts the capture;
// the next key event lands in the field (App.recordHotkey) or says what was
// wrong with it.
func (m *SettingsModel) hotkeyRow(c ui.C, name string) {
	field, label := m.hotkeyField(name)
	if field == nil {
		return
	}
	recording := m.recordingHotkey == name
	value := *field
	if recording {
		value = i18n.T("hotkey_recording")
	} else if value == "" {
		value = i18n.T("hotkey_none")
	}
	ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
		ui.Text(c, label).Width(fieldLabelWidth).Muted()
		ui.Text(c, value).Grow(1)
		if ui.Button(c, i18n.T("record_hotkey")).Ghost().Clicked() {
			m.recordingHotkey = name
			m.hotkeyConflict, m.hotkeyConflictWith, m.hotkeyError = "", "", ""
		}
	})
	if recording {
		ui.Text(c, i18n.T("hotkey_recording_esc")).Muted().FontSize(11)
	}
	if m.hotkeyConflict == name && m.hotkeyConflictWith != "" {
		ui.Text(c, strings.ReplaceAll(i18n.T("hotkey_conflict_with"), "{name}", m.hotkeyConflictWith)).Muted().FontSize(11)
	}
	if m.hotkeyError != "" {
		ui.Text(c, i18n.T("hotkey_unsupported")).Muted().FontSize(11)
	}
	if name == "sequential" && !m.Store.SequentialMode {
		ui.Text(c, i18n.T("sequential_paste_hotkey_inactive_hint")).Muted().FontSize(11)
	}
}

// persist writes the settings and asks the app to re-apply them (hotkeys,
// theme, network).
func (m *SettingsModel) persist() {
	m.Store.Save(m.backend)
	if m.OnSave != nil {
		m.OnSave()
	}
}

// saveOnly writes the settings without re-applying them: a value that is still
// being typed is stored, but the app must not rebuild its hotkeys and network
// stack on every keystroke.
func (m *SettingsModel) saveOnly() { m.Store.Save(m.backend) }

// flushSecrets writes the password edits that were waiting for the user to
// finish typing (a half-typed password must not reach the OS secret store).
func (m *SettingsModel) flushSecrets() {
	if len(m.pendingSecrets) == 0 {
		return
	}
	sec := LoadSecrets()
	for account, value := range m.pendingSecrets {
		switch account {
		case secretWebDAV:
			sec.WebDAVPassword = value
		case secretMQTT:
			sec.MqttPassword = value
		}
	}
	sec.SaveSecrets()
	m.pendingSecrets = nil
}

// apply commits the edits that were waiting: the password drafts and the
// re-apply of everything a text, number or secret edit touched. It runs when
// the user presses Enter in a field, changes another control, or closes the
// window — never on a keystroke.
func (m *SettingsModel) apply() {
	if !m.pendingApply && len(m.pendingSecrets) == 0 {
		return
	}
	m.flushSecrets()
	m.pendingApply = false
	m.persist()
}

// endSession drops the state that must not outlive an open settings window: a
// hotkey still waiting for a combination would swallow the first key press of
// the next session, and a revealed share code would still be on screen.
func (m *SettingsModel) endSession() {
	m.recordingHotkey = ""
	m.hotkeyConflict, m.hotkeyConflictWith, m.hotkeyError = "", "", ""
	m.qrRevealed = nil
	m.confirmE2E, m.pendingE2E = false, ""
}

// themeLabel is a theme mode's display name (P4).
func themeLabel(mode string) string {
	switch mode {
	case "light":
		return i18n.T("theme_light")
	case "dark":
		return i18n.T("theme_dark")
	default:
		return i18n.T("theme_auto")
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

// settingString/settingBool/settingIntClamped are the P3 load helpers: a
// missing or broken row falls back to the default instead of failing.
func settingString(s *store.Store, key string) string {
	if v, ok, err := s.SettingGet(key); err == nil && ok {
		return v
	}
	return ""
}

func settingBool(s *store.Store, key string) bool {
	return settingBoolDefault(s, key, false)
}

func settingBoolDefault(s *store.Store, key string, def bool) bool {
	v, ok, err := s.SettingGet(key)
	if err != nil || !ok {
		return def
	}
	return v == "true" || v == "1"
}

func settingIntClamped(s *store.Store, key string, def, lo, hi int) int {
	v, ok, err := s.SettingGet(key)
	if err != nil || !ok {
		return def
	}
	n, err := atoiUI(v)
	if err != nil {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// atoiUI parses a whole number. Anything else — an empty field, "30abc", "3.7"
// — is an error, so a number field can say what is wrong instead of storing a
// prefix of what was typed.
func atoiUI(v string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(v))
}

func loadContentPrefs(s *store.Store) ContentPrefs {
	prefs := defaultContentPrefs()
	v, ok, err := s.SettingGet(keyCloudSyncContentPrefs)
	if err != nil || !ok || v == "" {
		return prefs
	}
	if err := json.Unmarshal([]byte(v), &prefs); err != nil {
		return defaultContentPrefs()
	}
	return prefs
}

// Secrets are the credentials the OS keeps, not SQLite: the WebDAV password,
// the MQTT password and the E2E key. Empty values delete (the secret store
// rejects an empty secret).
type Secrets struct {
	WebDAVPassword string
	MqttPassword   string
	E2EKey         string
}

const secretService = "xclip"

// The secret-store accounts the three credentials live under.
const (
	secretWebDAV = "webdav_password"
	secretMQTT   = "mqtt_password"
	secretE2E    = "e2e_key"
)

// LoadSecrets reads the three secrets; ErrSecretNotFound reads as empty.
func LoadSecrets() Secrets {
	return Secrets{
		WebDAVPassword: loadSecretUI(secretWebDAV),
		MqttPassword:   loadSecretUI(secretMQTT),
		E2EKey:         loadSecretUI(secretE2E),
	}
}

func loadSecretUI(account string) string {
	data, err := app.LoadSecret(secretService, account)
	if err != nil || len(data) == 0 {
		return ""
	}
	return string(data)
}

// SaveSecrets stores every non-empty secret; an emptied field deletes its
// entry (a stored empty string is rejected by the secret store).
func (sec Secrets) SaveSecrets() {
	saveOrDeleteUI(secretWebDAV, sec.WebDAVPassword)
	saveOrDeleteUI(secretMQTT, sec.MqttPassword)
	saveOrDeleteUI(secretE2E, sec.E2EKey)
}

func saveOrDeleteUI(account, value string) {
	if value == "" {
		_ = app.DeleteSecret(secretService, account)
		return
	}
	_ = app.StoreSecret(secretService, account, []byte(value))
}
