package uiapp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/imps"
	"xclip/internal/platwin"
	"xclip/internal/store"
	"xclip/internal/xfer"
)

func openSettingsPage(t *testing.T, m *SettingsModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "设置", Width: 640, Height: 3200}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func TestSettingsPageRenders(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabGeneral, 0)
	snap := driver.Snapshot()
	joined := strings.Join(labelValues(snap), "|")
	for _, want := range []string{
		// The strip names every page; the page the window opens on carries its
		// own controls. What the other pages hold is checked on those pages.
		i18n.T("general_settings"),
		i18n.T("clipboard_settings"),
		i18n.T("settings_section_paste"),
		i18n.T("settings_section_privacy"),
		i18n.T("settings_section_shortcuts"),
		i18n.T("sync_settings_group"),
		i18n.T("data_management"),
		i18n.T("language"),
		i18n.T("theme"),
		i18n.T("split_view"),
		i18n.T("autostart"),
		i18n.T("edge_docking"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("settings page missing %q (have %s)", want, joined)
		}
	}
}

func TestAutostartToggle(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	// Wire the autostart side effect the way the app does.
	m.OnAutostart = func(enabled bool) error {
		autostartCalls = append(autostartCalls, enabled)
		return nil
	}
	autostartCalls = nil
	driver := openSettingsOn(t, m, settingsTabGeneral, 0)
	// Click the autostart switch: find its hit by label.
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == i18n.T("autostart") && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(autostartCalls) == 0 {
		t.Fatal("autostart toggle did not fire")
	}
	if !st.Autostart {
		t.Fatal("autostart setting not flipped")
	}
	// Persisted.
	back := LoadSettings(s)
	if !back.Autostart {
		t.Fatal("autostart not saved")
	}
}

var autostartCalls []bool

func TestSettingsPageLanguageSwitch(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabGeneral, 0)
	// The language Select is the first Select on the page: the tab strip's
	// segments are hits too, so a control's position finds nothing. Click it
	// open, then click "English" in the open list.
	selects := settingsSelects(driver)
	if len(selects) == 0 {
		t.Fatal("no select on the page")
	}
	b := selects[0].Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	opened := false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "English" && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			opened = true
			break
		}
	}
	if !opened {
		t.Fatal("English option not reachable")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if st.Language != "en" {
		t.Fatalf("language = %q, want en", st.Language)
	}
	if i18n.Current() != i18n.EN {
		t.Fatalf("i18n current = %q", i18n.Current())
	}
	if got := i18n.T("settings"); got != "Settings" {
		t.Fatalf("T(settings) after switch = %q", got)
	}
}

// openSettingsOn opens the settings page with one of its tabs selected: the
// strip is what a user clicks, and a test driving a control on another page has
// to start on that page (the emoji panel's tests set m.Tab the same way).
func openSettingsOn(t *testing.T, m *SettingsModel, tab string, height int) *app.Driver {
	t.Helper()
	m.Tab = tab
	if height <= 0 {
		// The window's own height: a page shorter than its content paints only
		// what the viewport shows, so a test that looks for the last row of a
		// page needs the real window.
		height = 3200
	}
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "设置", Width: 640, Height: height}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

// settingsSelects returns the page's Select controls in declaration order (the
// language and the theme on the 常规 page). The tab strip's segments are hits
// too, so a control's position on the page is not enough to find one.
func settingsSelects(driver *app.Driver) []gfx.Hit {
	var out []gfx.Hit
	for _, h := range driver.Snapshot().Hits {
		if h.Role == gfx.RoleCombobox && !h.IsLabel {
			out = append(out, h)
		}
	}
	return out
}

func labelValues(snap app.Snapshot) []string {
	out := make([]string, 0, len(snap.Labels))
	for _, l := range snap.Labels {
		out = append(out, l.Value)
	}
	return out
}

func TestNoteEditorSeedsExistingNote(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := store.Entry{ContentType: "text", Content: "x", Preview: "x", SourceApp: "t", Note: "existing note", Timestamp: 1, CreatedAt: 1, SortAt: 1}
	id, err := s.Insert(&e)
	if err != nil {
		t.Fatal(err)
	}
	back, _ := s.Get(id)
	m := &NoteModel{Store: s, Entry: back, Text: back.Note}
	if m.Text != "existing note" {
		t.Fatalf("note editor text = %q, want the existing note", m.Text)
	}
	// Confirm saves through OnSave; Cancel and Confirm both close.
	var savedNote string
	closed := false
	m.OnSave = func(note string) { savedNote = note }
	m.Close = func() { closed = true }
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Width: 480, Height: 320}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	m.Text = "edited note"
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == i18n.T("confirm") && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if savedNote != "edited note" {
		t.Fatalf("saved note = %q", savedNote)
	}
	if !closed {
		t.Fatal("confirm did not close the window")
	}
}

func TestSettingsP2Defaults(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	cases := []struct {
		name string
		got  any
		want any
	}{
		{"DeleteAfterPaste", st.DeleteAfterPaste, false},
		// XClip's CHANGED_DEFAULTS: a fresh store gets false (the reviewer
		// caught the old default recording it backwards).
		{"MoveToTopAfterPaste", st.MoveToTopAfterPaste, false},
		{"ClickCopyOnly", st.ClickCopyOnly, false},
		{"PrivacyProtection", st.PrivacyProtection, false},
		{"SequentialMode", st.SequentialMode, false},
		{"ArrowKeySelection", st.ArrowKeySelection, true},
		{"CaptureFiles", st.CaptureFiles, true},
		{"CaptureRichText", st.CaptureRichText, false},
		{"SequentialHotkey", st.SequentialHotkey, "Alt+V"},
		{"PlainPasteHotkey", st.PlainPasteHotkey, "Alt+Shift+V"},
		{"QuickPasteModifier", st.QuickPasteModifier, "disabled"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s default = %v, want %v", c.name, c.got, c.want)
		}
	}
	if strings.Join(st.PrivacyKinds, ",") != "phone,idcard,email,secret" {
		t.Errorf("PrivacyKinds default = %v", st.PrivacyKinds)
	}
	if len(st.PrivacyCustomRules) != 0 {
		t.Errorf("PrivacyCustomRules default = %v", st.PrivacyCustomRules)
	}
	if len(st.EmojiFavorites) != 0 {
		t.Errorf("EmojiFavorites default = %v", st.EmojiFavorites)
	}
}

func TestSettingsP2RoundTrip(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	st.DeleteAfterPaste = true
	st.MoveToTopAfterPaste = false
	st.ClickCopyOnly = true
	st.PrivacyProtection = true
	st.PrivacyKinds = []string{"phone", "email"}
	st.PrivacyCustomRules = []string{`\d{6}`}
	st.SequentialMode = true
	st.SequentialHotkey = "Ctrl+Shift+V"
	st.PlainPasteHotkey = "Ctrl+Shift+Z"
	st.QuickPasteModifier = "alt"
	st.ArrowKeySelection = false
	st.CaptureFiles = false
	st.CaptureRichText = true
	st.EmojiFavorites = []string{"fav_a.png", "fav_b.png"}
	st.Save(s)

	back := LoadSettings(s)
	if back.DeleteAfterPaste != true || back.MoveToTopAfterPaste != false || back.ClickCopyOnly != true {
		t.Errorf("paste toggles: %+v", back)
	}
	if !back.PrivacyProtection || strings.Join(back.PrivacyKinds, ",") != "phone,email" {
		t.Errorf("privacy: %+v", back)
	}
	if len(back.PrivacyCustomRules) != 1 || back.PrivacyCustomRules[0] != `\d{6}` {
		t.Errorf("custom rules: %v", back.PrivacyCustomRules)
	}
	if !back.SequentialMode || back.SequentialHotkey != "Ctrl+Shift+V" || back.PlainPasteHotkey != "Ctrl+Shift+Z" {
		t.Errorf("sequential: %+v", back)
	}
	if back.QuickPasteModifier != "alt" || back.ArrowKeySelection != false {
		t.Errorf("quick paste/arrow: %+v", back)
	}
	if back.CaptureFiles != false || back.CaptureRichText != true {
		t.Errorf("capture: %+v", back)
	}
	if strings.Join(back.EmojiFavorites, ",") != "fav_a.png,fav_b.png" {
		t.Errorf("favorites: %v", back.EmojiFavorites)
	}
}

func TestSettingsClipboardGroup(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabClipboard, 0)
	joined := strings.Join(labelValues(driver.Snapshot()), "|")
	for _, want := range []string{
		i18n.T("clipboard_settings"),
		i18n.T("merge_duplicates"),
		i18n.T("persistent_storage"),
		i18n.T("max_history"),
		i18n.T("capture_files"),
		i18n.T("capture_rich_text"),
		i18n.T("auto_paste"),
		i18n.T("sound_effects"),
		i18n.T("paste_sound"),
		i18n.T("sound_mute"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("clipboard group missing %q (have %s)", want, truncateForTest(joined, 600))
		}
	}
}

// TestSettingsPasteGroup: the paste policies are their own page now.
func TestSettingsPasteGroup(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabPaste, 0)
	joined := strings.Join(labelValues(driver.Snapshot()), "|")
	for _, want := range []string{
		i18n.T("settings_section_paste"),
		i18n.T("delete_after_paste"),
		i18n.T("move_to_top_after_paste"),
		i18n.T("click_copy_only"),
		i18n.T("arrow_key_selection"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("paste group missing %q", want)
		}
	}
}

func TestSettingsPrivacyGroup(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabPrivacy, 0)
	joined := strings.Join(labelValues(driver.Snapshot()), "|")
	for _, want := range []string{
		i18n.T("settings_section_privacy"),
		i18n.T("privacy_protection"),
		i18n.T("privacy_kind_phone"),
		i18n.T("privacy_kind_idcard"),
		i18n.T("privacy_kind_email"),
		i18n.T("privacy_kind_secret"),
		i18n.T("privacy_kind_password"),
		i18n.T("privacy_kind_url"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("privacy group missing %q", want)
		}
	}
}

func TestSettingsDataGroup(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	var opened bool
	m.OpenDataFolder = func() { opened = true }
	driver := openSettingsOn(t, m, settingsTabData, 6000)
	joined := strings.Join(labelValues(driver.Snapshot()), "|")
	if !strings.Contains(joined, i18n.T("data_management")) {
		t.Fatal("data group missing")
	}
	if !clickHit(t, driver, i18n.T("open_data_folder")) {
		t.Fatal("open data folder button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Fatal("open data folder did not fire")
	}
}

// TestSettingsAboutOpensAfterPaint: the about window is native, so opening
// it from this page's button during the paint would nest a repaint and re-run
// the click. It must run after the event pass, exactly once.
func TestSettingsAboutOpensAfterPaint(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	m.Tab = settingsTabData
	var canvas *gfx.Canvas
	calls, duringPaint := 0, false
	m.OpenAbout = func() {
		calls++
		if _, delivering := canvas.ClickInfo(); delivering {
			duringPaint = true
		}
	}
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		canvas = c.Canvas()
		m.Page(c)
	}})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Width: 640, Height: 6000}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if !clickHit(t, driver, i18n.T("settings_about")) {
		t.Fatal("about button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("about opened %d times for one click, want 1", calls)
	}
	if duringPaint {
		t.Fatal("about opened during the paint; a nested repaint re-runs the click")
	}
}

func TestSettingsHotkeyDisplay(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabShortcuts, 0)
	joined := strings.Join(labelValues(driver.Snapshot()), "|")
	for _, want := range []string{
		i18n.T("global_hotkey"),
		i18n.T("search_hotkey_label"),
		i18n.T("sequential_paste_hotkey_label"),
		i18n.T("plain_paste_hotkey_label"),
		i18n.T("quick_paste_modifier"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("hotkey display missing %q", want)
		}
	}
	if !strings.Contains(joined, defaultOpenHotkey) {
		t.Fatalf("open hotkey value missing: %s", joined)
	}
}

func TestSettingsP3Defaults(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	if st.CloudSyncEnabled || st.MqttEnabled || st.MqttNotification == false && false {
		// defaults: sync off, mqtt off, notification on
	}
	if st.CloudSyncEnabled {
		t.Fatal("cloud sync should default off")
	}
	if st.MqttEnabled {
		t.Fatal("mqtt should default off")
	}
	if !st.MqttNotification {
		t.Fatal("mqtt notifications should default on")
	}
	if st.CloudSyncIntervalSec != 120 || st.CloudSyncSnapshotInterval != 720 {
		t.Fatalf("intervals = %d/%d, want 120/720", st.CloudSyncIntervalSec, st.CloudSyncSnapshotInterval)
	}
	if st.MqttPort != 443 {
		t.Fatalf("mqtt port = %d, want 443", st.MqttPort)
	}
	if st.CloudSyncBasePath != "xclip-sync" {
		t.Fatalf("base path = %q", st.CloudSyncBasePath)
	}
	if st.CloudSyncContent != (ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}) {
		t.Fatalf("content prefs = %+v", st.CloudSyncContent)
	}
}

func TestSettingsP3RoundTrip(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := &Settings{
		Language: "zh", OpenHotkey: "Alt+C", SearchHotkey: "Alt+F",
		Dedup: true, Persistence: true, MaxHistory: 500,
		MoveToTopAfterPaste: true, ArrowKeySelection: true, CaptureFiles: true,
		SequentialHotkey: "Alt+V", PlainPasteHotkey: "Alt+Shift+V",
		QuickPasteModifier: "disabled", PrivacyKinds: []string{"phone"},
		CloudSyncEnabled: true, CloudSyncURL: "https://dav.example/", CloudSyncUser: "user",
		CloudSyncBasePath: "my-sync", CloudSyncIntervalSec: 300, CloudSyncSnapshotInterval: 60,
		CloudSyncContent: ContentPrefs{Text: true, Image: false, FilePath: true, Emoji: false},
		MqttEnabled:      true, MqttServer: "broker.example", MqttPort: 8883,
		MqttUser: "mu", MqttTopic: "xclip/xclip_x", MqttNotification: false,
		E2EFingerprint: "ABCD-1234",
	}
	st.Save(s)
	back := LoadSettings(s)
	if !back.CloudSyncEnabled || back.CloudSyncURL != "https://dav.example/" || back.CloudSyncUser != "user" ||
		back.CloudSyncBasePath != "my-sync" || back.CloudSyncIntervalSec != 300 || back.CloudSyncSnapshotInterval != 60 {
		t.Fatalf("webdav round trip: %+v", back)
	}
	if back.CloudSyncContent != (ContentPrefs{Text: true, FilePath: true}) {
		t.Fatalf("prefs round trip: %+v", back.CloudSyncContent)
	}
	if !back.MqttEnabled || back.MqttServer != "broker.example" || back.MqttPort != 8883 ||
		back.MqttUser != "mu" || back.MqttTopic != "xclip/xclip_x" || back.MqttNotification ||
		back.E2EFingerprint != "ABCD-1234" {
		t.Fatalf("mqtt round trip: %+v", back)
	}
	// Clamping: an out-of-range row reads back clamped.
	_ = s.SettingSet(keyCloudSyncIntervalSec, "99999")
	_ = s.SettingSet(keyMqttPort, "0")
	back2 := LoadSettings(s)
	if back2.CloudSyncIntervalSec != 3600 || back2.MqttPort != 1 {
		t.Fatalf("clamped = %d/%d", back2.CloudSyncIntervalSec, back2.MqttPort)
	}
}

func TestContentPrefsWidens(t *testing.T) {
	before := ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
	wider := ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
	if wider.Widens(before) {
		t.Fatal("identical prefs should not widen")
	}
	narrower := ContentPrefs{Text: true, Image: false, FilePath: true, Emoji: true}
	if narrower.Widens(before) {
		t.Fatal("narrowing should not widen")
	}
	grown := ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: false}
	grown2 := ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
	if !grown2.Widens(grown) {
		t.Fatal("emoji off→on should widen")
	}
}

func TestSplitViewSettingRoundTrip(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	// Split view defaults off: the list is single-column until the user turns
	// the detail pane on (the layout TieZ shows in its default state).
	if st.SplitView {
		t.Fatal("split view should default off (single-column list)")
	}
	st.SplitView = true
	st.Save(s)
	if !LoadSettings(s).SplitView {
		t.Fatal("split view on did not persist")
	}
}

func TestBootWiresSplitView(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SettingSet("app.split_view", "false"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	if a.main.SplitView {
		t.Fatal("boot ignored the split_view=false setting")
	}
}

func TestPrivacyKindsPersist(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabPrivacy, 6000)
	// The type switches are inert until 隐藏敏感内容 is on — they do nothing
	// while it is off, so the master switch goes on first.
	if !clickHit(t, driver, i18n.T("privacy_protection")) {
		t.Fatal("privacy master switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// Flip 手机号 off (it is on by default).
	if !clickHit(t, driver, i18n.T("privacy_kind_phone")) {
		t.Fatal("phone kind switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, k := range st.PrivacyKinds {
		if k == "phone" {
			t.Fatal("phone still in the kinds after the flip")
		}
	}
	// And it persists through a reload.
	back := LoadSettings(s)
	for _, k := range back.PrivacyKinds {
		if k == "phone" {
			t.Fatal("phone survived the reload (not persisted)")
		}
	}
	// Flip it back on.
	if !clickHit(t, driver, i18n.T("privacy_kind_phone")) {
		t.Fatal("phone kind switch missing on the second pass")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	back2 := LoadSettings(s)
	var found bool
	for _, k := range back2.PrivacyKinds {
		if k == "phone" {
			found = true
		}
	}
	if !found {
		t.Fatalf("phone did not come back: %v", back2.PrivacyKinds)
	}
}

func TestCustomRulesPersistNewlineFormat(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabPrivacy, 6000)
	// The rules area is inert while 隐藏敏感内容 is off.
	if !clickHit(t, driver, i18n.T("privacy_protection")) {
		t.Fatal("privacy master switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// Type a rule with a comma into the rules area (the review's important
	// #5: the comma must survive — the store format is newline-joined).
	rulesLabel := i18n.T("privacy_protection_custom_rules")
	var hit bool
	for _, h := range driver.Snapshot().Hits {
		if h.Label == rulesLabel && !h.IsLabel {
			hit = true
			b := h.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if !hit {
		t.Fatal("rules area missing")
	}
	if err := driver.Type(`\d{2,4},[a,b]+`); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// The model holds the rule intact (the comma is part of one line).
	rules := strings.Join(st.PrivacyCustomRules, "|")
	if !strings.Contains(rules, `[a,b]+`) {
		t.Fatalf("rules = %q, the comma was split", rules)
	}
	// Persist and reload.
	st.Save(s)
	back := LoadSettings(s)
	if len(back.PrivacyCustomRules) == 0 {
		t.Fatal("rules did not persist")
	}
	if strings.Join(back.PrivacyCustomRules, "|") != rules {
		t.Fatalf("reload = %q, want %q", strings.Join(back.PrivacyCustomRules, "|"), rules)
	}
}

func TestAutoPasteSwitchPersists(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	if st.AutoPaste {
		t.Fatal("auto paste should default off")
	}
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabClipboard, 6000)
	if !clickHit(t, driver, i18n.T("auto_paste")) {
		t.Fatal("auto paste switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !st.AutoPaste {
		t.Fatal("the switch did not flip the setting")
	}
	back := LoadSettings(s)
	if !back.AutoPaste {
		t.Fatal("auto paste did not persist")
	}
}

func TestSectionHeadersHaveDividers(t *testing.T) {
	// The UI pass: every settings page's heading is followed by a hairline
	// divider, so the pane reads as one group instead of a list. The strip's
	// own segments carry the same words, so the heading is the LAST label with
	// that value (the pane is declared after the strip).
	pages := []struct{ id, heading string }{
		{settingsTabGeneral, "general_settings"},
		{settingsTabClipboard, "clipboard_settings"},
		{settingsTabPaste, "settings_section_paste"},
		{settingsTabPrivacy, "settings_section_privacy"},
		{settingsTabShortcuts, "settings_section_shortcuts"},
		{settingsTabSync, "sync_settings_group"},
		{settingsTabData, "data_management"},
	}
	for _, page := range pages {
		s, err := store.Open("")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		m := NewSettingsModel(s, LoadSettings(s))
		// The data page's buttons are all optional; wire them so the page has
		// something to show.
		m.OpenDataFolder = func() {}
		m.OpenImport = func() {}
		m.OpenAbout = func() {}
		m.ClearHistory = func() int { return 0 }
		m.Tab = page.id
		driver := openTallSettingsPage(t, m, 6000)
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
		snap := driver.Snapshot()
		heading := float32(-1)
		for _, l := range snap.Labels {
			if l.Value == i18n.T(page.heading) {
				heading = l.Bounds.Y + l.Bounds.Height
			}
		}
		if heading < 0 {
			t.Fatalf("the %s page has no %q heading", page.id, page.heading)
		}
		dividers := 0
		for _, p := range snap.Primitives {
			if p.Kind == app.RectanglePrimitive && p.Bounds.Height > 0 && p.Bounds.Height <= 2 &&
				p.Bounds.Y >= heading && p.Bounds.Y < heading+40 {
				dividers++
			}
		}
		if dividers < 1 {
			t.Fatalf("the %s page's %q heading has no divider under it", page.id, page.heading)
		}
	}
}

func TestImportReportLine(t *testing.T) {
	// The data group's import result renders the report's counts.
	rep := &imps.Report{Source: "C:/Ditto/Ditto.db", Scanned: 10, Imported: 6, Duplicates: 3, Unsupported: 1, Failed: 0}
	line := importReportLine(rep)
	for _, want := range []string{"C:/Ditto/Ditto.db", "6", "3", "1"} {
		if !strings.Contains(line, want) {
			t.Fatalf("report line %q missing %q", line, want)
		}
	}
	// Warnings append.
	rep.Warnings = []string{"lID 7: boom"}
	if !strings.Contains(importReportLine(rep), "boom") {
		t.Fatal("warning missing from the report line")
	}
}

func TestTransferReportLine(t *testing.T) {
	rep := &xfer.Report{Transferred: 7, Excluded: 2}
	line := transferReportLine(rep)
	if !strings.Contains(line, "7") || !strings.Contains(line, "2") {
		t.Fatalf("transfer line %q missing counts", line)
	}
	if strings.Contains(line, "{") {
		t.Fatalf("transfer line %q left a placeholder", line)
	}
	// An import is worded as an import, not as an export.
	rep.Import = true
	if imported := transferReportLine(rep); imported == line {
		t.Fatal("import report reads as an export")
	}
}

func TestThemeRoundTrip(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Empty store → auto.
	if st := LoadSettings(s); st.Theme != "auto" {
		t.Fatalf("default theme = %q, want auto", st.Theme)
	}
	// A stored value reads back.
	if err := s.SetSettingForTest(keyTheme, "dark"); err != nil {
		t.Fatal(err)
	}
	if st := LoadSettings(s); st.Theme != "dark" {
		t.Fatalf("theme = %q, want dark", st.Theme)
	}
	// A bad value falls back to auto.
	if err := s.SetSettingForTest(keyTheme, "xyz"); err != nil {
		t.Fatal(err)
	}
	if st := LoadSettings(s); st.Theme != "auto" {
		t.Fatalf("bad theme = %q, want auto", st.Theme)
	}
	// Save persists the current value.
	st := LoadSettings(s)
	st.Theme = "light"
	st.Save(s)
	if st2 := LoadSettings(s); st2.Theme != "light" {
		t.Fatalf("saved theme = %q, want light", st2.Theme)
	}
}

func TestThemeSelectRenders(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabGeneral, 0)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	labels := labelValues(driver.Snapshot())
	// The theme select's current value (auto) shows as a label.
	found := false
	for _, l := range labels {
		if l == themeLabel("auto") {
			found = true
		}
	}
	if !found {
		t.Fatalf("theme select value missing; labels=%q", labels)
	}
}

func TestThemeSelectSwitches(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabGeneral, 0)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// The theme select is the second Select on the page (the language is the
	// first); the tab strip's segments are hits too, so the controls are found
	// by their role rather than by their position on the page.
	selects := settingsSelects(driver)
	if len(selects) < 2 {
		t.Fatalf("theme select hit not found; selects=%d hits=%q", len(selects), hitLabels(driver.Snapshot()))
	}
	b := selects[1].Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	picked := false
	for _, h := range driver.Snapshot().Hits {
		if h.Label == themeLabel("dark") && !h.IsLabel {
			if err := driver.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			picked = true
			break
		}
	}
	if !picked {
		t.Fatalf("dark option not reachable; hits=%q", hitLabels(driver.Snapshot()))
	}
	if st.Theme != "dark" {
		t.Fatalf("theme = %q, want dark", st.Theme)
	}
	// It persisted.
	v, ok, err := s.SettingGet(keyTheme)
	if err != nil || !ok || v != "dark" {
		t.Fatalf("stored theme = %q ok=%v, want dark", v, ok)
	}
}

func TestKeyEventToHotkey(t *testing.T) {
	cases := []struct {
		e    gfx.KeyEvent
		want string
	}{
		{gfx.KeyEvent{Key: 0, Text: "c", Modifiers: gfx.ModifierAlt}, "Alt+C"},
		{gfx.KeyEvent{Key: 0, Text: "f", Modifiers: gfx.ModifierAlt | gfx.ModifierShift}, "Alt+Shift+F"},
		{gfx.KeyEvent{Key: 0, Text: "1", Modifiers: gfx.ModifierControl}, "Ctrl+1"},
		{gfx.KeyEvent{Key: gfx.KeySpace, Modifiers: gfx.ModifierControl}, "Ctrl+Space"},
		{gfx.KeyEvent{Key: gfx.KeyEnter, Modifiers: gfx.ModifierControl | gfx.ModifierAlt}, "Ctrl+Alt+Enter"},
		{gfx.KeyEvent{Key: gfx.KeyF5}, "F5"},
		{gfx.KeyEvent{Key: gfx.KeyUnknown, Text: ""}, ""},
		{gfx.KeyEvent{Key: 0, Text: "ab"}, ""},
	}
	for _, c := range cases {
		if got := keyEventToHotkey(c.e); got != c.want {
			t.Fatalf("keyEventToHotkey(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
}

func TestHotkeyRecordFlow(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	// Nothing recording → the event is not consumed.
	if m.recordHotkey(gfx.KeyEvent{Key: 0, Text: "c", Modifiers: gfx.ModifierAlt}) {
		t.Fatal("recordHotkey consumed with nothing recording")
	}
	// Start recording the open hotkey.
	m.recordingHotkey = "open"
	// A combination the search field already uses (Alt+F) conflicts.
	if !m.recordHotkey(gfx.KeyEvent{Key: 0, Text: "f", Modifiers: gfx.ModifierAlt}) {
		t.Fatal("conflicting combo not consumed")
	}
	if m.hotkeyConflict != "open" {
		t.Fatalf("conflict = %q, want open", m.hotkeyConflict)
	}
	if st.OpenHotkey != defaultOpenHotkey {
		t.Fatalf("conflict changed the field: %q", st.OpenHotkey)
	}
	// A free combination (Alt+K) is stored and persisted.
	m.recordingHotkey = "open"
	if !m.recordHotkey(gfx.KeyEvent{Key: 0, Text: "k", Modifiers: gfx.ModifierAlt}) {
		t.Fatal("free combo not consumed")
	}
	if st.OpenHotkey != "Alt+K" {
		t.Fatalf("open hotkey = %q, want Alt+K", st.OpenHotkey)
	}
	if m.recordingHotkey != "" {
		t.Fatal("still recording after a successful pick")
	}
	if v, ok, _ := s.SettingGet(keyOpenHotkey); !ok || v != "Alt+K" {
		t.Fatalf("stored open hotkey = %q ok=%v", v, ok)
	}
}

func TestHotkeyRowsRender(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabShortcuts, 0)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	labels := hitLabels(driver.Snapshot())
	// Four record buttons (one per editable hotkey).
	count := 0
	for _, l := range labels {
		if l == i18n.T("record_hotkey") {
			count++
		}
	}
	if count != 4 {
		t.Fatalf("record buttons = %d, want 4; labels=%q", count, labels)
	}
}

func TestSettingHintsRender(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabGeneral, 0)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// Every switch/field with a hint carries one: the autostart switch's hint
	// ("登录系统后自动运行。") must be reachable as a tooltip on its hit.
	found := false
	for _, h := range driver.Snapshot().Hits {
		if h.Label == i18n.T("autostart") && !h.IsLabel {
			if strings.Contains(h.Hint, "自动运行") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("autostart hint not on its hit; hits=%q", hitLabels(driver.Snapshot()))
	}
}
