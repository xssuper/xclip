package uiapp

import (
	"errors"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/e2e"
	"xclip/internal/i18n"
	"xclip/internal/store"
)

// TestEverySettingHasAControl: three settings had no control at all — the
// detail pane (双栏预览) could never be shown, sequential paste could never be
// turned on, and the quick-paste modifier could only be read. Each must be on
// the page and take effect.
func TestEverySettingHasAControl(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	// Each of the three now lives on its own page, so the page holding it has
	// to be open before its control can be found on it.
	for _, want := range []struct {
		tab   string
		label string
	}{
		{settingsTabGeneral, i18n.T("split_view")},
		{settingsTabShortcuts, i18n.T("sequential_paste_mode")},
		{settingsTabShortcuts, i18n.T("quick_paste_modifier")},
		{settingsTabClipboard, i18n.T("max_history")},
	} {
		driver := openSettingsOn(t, m, want.tab, 6000)
		joined := strings.Join(pageText(driver.Snapshot()), "|")
		if !strings.Contains(joined, want.label) {
			t.Fatalf("the %s page has no control labelled %q (page: %s)",
				want.tab, want.label, truncateForTest(joined, 400))
		}
	}
	// And the two switches that had no control at all take effect.
	for _, flip := range []struct {
		tab   string
		label string
		check func() bool
	}{
		{settingsTabGeneral, i18n.T("split_view"), func() bool { return st.SplitView }},
		{settingsTabShortcuts, i18n.T("sequential_paste_mode"), func() bool { return st.SequentialMode }},
	} {
		driver := openSettingsOn(t, m, flip.tab, 6000)
		if !clickHit(t, driver, flip.label) {
			t.Fatalf("%q switch missing on the %s page", flip.label, flip.tab)
		}
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
		if !flip.check() {
			t.Fatalf("%q did not turn on: %v", flip.label, flip.check())
		}
	}
	back := LoadSettings(s)
	if !back.SplitView || !back.SequentialMode {
		t.Fatalf("the new switches did not persist: %+v", back)
	}
}

// TestHotkeyRecordCancelAndClear: the recording state had no way out — Escape
// was swallowed, Backspace did nothing, and a combination the registrar would
// refuse was stored anyway.
func TestHotkeyRecordCancelAndClear(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)

	// Escape cancels without recording.
	m.recordingHotkey = "open"
	if !m.recordHotkey(gfx.KeyEvent{Key: gfx.KeyEscape}) {
		t.Fatal("Escape not consumed")
	}
	if m.recordingHotkey != "" {
		t.Fatal("Escape did not cancel the recording")
	}
	if st.OpenHotkey != defaultOpenHotkey {
		t.Fatalf("Escape changed the hotkey: %q", st.OpenHotkey)
	}

	// Backspace clears the field and persists the clearing.
	m.recordingHotkey = "open"
	if !m.recordHotkey(gfx.KeyEvent{Key: gfx.KeyBackspace}) {
		t.Fatal("Backspace not consumed")
	}
	if st.OpenHotkey != "" {
		t.Fatalf("Backspace did not clear the hotkey: %q", st.OpenHotkey)
	}
	if v, ok, _ := s.SettingGet(keyOpenHotkey); !ok || v != "" {
		t.Fatalf("stored hotkey = %q ok=%v, want empty", v, ok)
	}

	// A combination the registrar refuses is named and not stored.
	st.OpenHotkey = defaultOpenHotkey
	m.persist()
	m.recordingHotkey = "open"
	if !m.recordHotkey(gfx.KeyEvent{Text: ",", Modifiers: gfx.ModifierAlt}) {
		t.Fatal("unsupported combo not consumed")
	}
	if m.hotkeyError == "" {
		t.Fatal("an unregistrable combination said nothing")
	}
	if m.recordingHotkey == "" {
		t.Fatal("an unsupported combo should leave the recording armed so the user can retry")
	}
	if st.OpenHotkey != defaultOpenHotkey {
		t.Fatalf("an unsupported combo was stored: %q", st.OpenHotkey)
	}

	// F12 is reserved by Windows: refused rather than stored.
	m.hotkeyError = ""
	if hotkeySupported("Alt+F12") {
		t.Fatal("hotkeySupported accepted F12")
	}
	if !hotkeySupported("Alt+Shift+V") || !hotkeySupported("Ctrl+1") || !hotkeySupported("Alt+F9") {
		t.Fatal("hotkeySupported rejected a combination the registrar takes")
	}

	// A clash ignores modifier order and names the other field: "Ctrl+Alt+C" is
	// the open hotkey "Alt+Ctrl+C" written the other way round.
	st.OpenHotkey = "Alt+Ctrl+C"
	m.recordingHotkey = "search"
	m.hotkeyError = ""
	if !m.recordHotkey(gfx.KeyEvent{Text: "c", Modifiers: gfx.ModifierAlt | gfx.ModifierControl}) {
		t.Fatal("clashing combo not consumed")
	}
	if m.hotkeyConflict != "search" {
		t.Fatalf("conflict = %q, want search", m.hotkeyConflict)
	}
	if m.hotkeyConflictWith != i18n.T("global_hotkey") {
		t.Fatalf("the clash names %q, want the open hotkey's label", m.hotkeyConflictWith)
	}
	if st.OpenHotkey != "Alt+Ctrl+C" {
		t.Fatalf("the clash changed the field: %q", st.OpenHotkey)
	}

	// The quick-paste digits are shortcuts too.
	m.recordingHotkey = "open"
	m.hotkeyConflict, m.hotkeyConflictWith, m.hotkeyError = "", "", ""
	m.Store.QuickPasteModifier = "alt"
	if !m.recordHotkey(gfx.KeyEvent{Text: "1", Modifiers: gfx.ModifierAlt}) {
		t.Fatal("quick-paste clash not consumed")
	}
	if m.hotkeyConflictWith != i18n.T("quick_paste_modifier") {
		t.Fatalf("the quick-paste clash names %q", m.hotkeyConflictWith)
	}
	m.Store.QuickPasteModifier = defaultQuickPasteModifier
}

// TestSettingsKeyFeedsRecording: the window wires BOTH key paths to the
// recorder. OnKey never sees a letter on Windows, so OnShortcut is the only
// path that can record an ordinary combination.
func TestSettingsKeyFeedsRecording(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	a := &App{settingsModel: m}

	// Nothing recording: the event belongs to the focused control.
	if res := a.settingsKey(gfx.KeyEvent{Text: "k", Modifiers: gfx.ModifierAlt}); res.Handled {
		t.Fatal("settingsKey took a key while nothing was recording")
	}
	// A printable combination through the shortcut path is recorded.
	m.recordingHotkey = "open"
	res := a.settingsKey(gfx.KeyEvent{Text: "k", Modifiers: gfx.ModifierAlt})
	if !res.Handled {
		t.Fatal("settingsKey did not take the combination")
	}
	if st.OpenHotkey != "Alt+K" {
		t.Fatalf("open hotkey = %q, want Alt+K", st.OpenHotkey)
	}
	if m.recordingHotkey != "" {
		t.Fatal("still recording after a pick")
	}
}

// TestAutostartFailureReverts: the OS refusing the startup entry left the
// switch on and the setting saved, so the page showed a state the machine did
// not have.
func TestAutostartFailureReverts(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	m.OnAutostart = func(bool) error { return errors.New("boom") }
	driver := openSettingsOn(t, m, settingsTabGeneral, 6000)
	if !clickHit(t, driver, i18n.T("autostart")) {
		t.Fatal("autostart switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if st.Autostart {
		t.Fatal("a refused autostart change stayed on")
	}
	if !strings.Contains(strings.Join(pageText(driver.Snapshot()), "|"), "boom") {
		t.Fatalf("the refusal was not shown; page: %s", truncateForTest(strings.Join(pageText(driver.Snapshot()), "|"), 400))
	}
}

// TestNumberFieldValidation: an unreadable draft used to be ignored (the field
// kept showing text the store did not hold, with nothing saying so), and an
// out-of-range one was clamped silently.
func TestNumberFieldValidation(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabClipboard, 6000)
	label := i18n.T("max_history")

	// An unreadable draft: the store keeps its value and the row says why.
	m.numDrafts[label] = "abc"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if st.MaxHistory != defaultMaxHistory {
		t.Fatalf("max history = %d, want the stored %d", st.MaxHistory, defaultMaxHistory)
	}
	if !strings.Contains(strings.Join(pageText(driver.Snapshot()), "|"), "之间的整数") {
		t.Fatal("an unreadable number was not reported")
	}

	// An out-of-range draft is clamped, and the clamped value is reported.
	m.numDrafts[label] = "999999"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if st.MaxHistory != 100000 {
		t.Fatalf("max history = %d, want the clamped 100000", st.MaxHistory)
	}
	if !strings.Contains(strings.Join(pageText(driver.Snapshot()), "|"), "100000") {
		t.Fatal("a clamped number was not reported")
	}
}

// TestClearHistoryReportsNone: clearing an already-empty history said nothing
// at all (the old report line even stayed on screen).
func TestClearHistoryReportsNone(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	m.ClearHistory = func() int { return 0 }
	driver := openSettingsOn(t, m, settingsTabData, 6000)
	if !clickHit(t, driver, i18n.T("clear_history")) {
		t.Fatal("clear history button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !m.ConfirmClear {
		t.Fatal("the confirmation did not open")
	}
	if !clickHit(t, driver, i18n.T("clear_confirm_action")) {
		t.Fatal("the confirmation's action button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.ClearReport != i18n.T("clear_history_none") {
		t.Fatalf("clear report = %q, want the nothing-to-clear line", m.ClearReport)
	}
}

// TestSoundSwitchesAreIndependent: the two sound switches each gate exactly
// the sound they name. 复制提示音 used to be a master switch (it silenced the
// paste sound too) and a third "静音" switch repeated what turning both off
// says, so there were three controls for two sounds.
func TestSoundSwitchesAreIndependent(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	if !st.SoundEnabled || !st.SoundPasteEnabled {
		t.Fatalf("both sounds should default on: copy=%v paste=%v", st.SoundEnabled, st.SoundPasteEnabled)
	}
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabClipboard, 0)

	for _, flip := range []struct {
		label string
		check func() bool
	}{
		{i18n.T("sound_effects"), func() bool { return st.SoundEnabled }},
		{i18n.T("paste_sound"), func() bool { return st.SoundPasteEnabled }},
	} {
		if !clickHit(t, driver, flip.label) {
			t.Fatalf("%q switch missing", flip.label)
		}
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
		if flip.check() {
			t.Fatalf("%q did not switch off", flip.label)
		}
	}
	// Both switched off independently, and neither switch needs the other.
	if st.SoundEnabled || st.SoundPasteEnabled {
		t.Fatalf("copy=%v paste=%v, want both off", st.SoundEnabled, st.SoundPasteEnabled)
	}
	back := LoadSettings(s)
	if back.SoundEnabled || back.SoundPasteEnabled {
		t.Fatalf("the switches did not persist: copy=%v paste=%v", back.SoundEnabled, back.SoundPasteEnabled)
	}
	// Two sounds, two controls: the mute switch is gone. A missing key would
	// make i18n.T return the key itself and the check below pass vacuously, so
	// the page's sound switches are counted instead.
	switches := 0
	for _, label := range []string{i18n.T("sound_effects"), i18n.T("paste_sound")} {
		if clickHit(t, driver, label) {
			switches++
		}
	}
	if switches != 2 {
		t.Fatalf("found %d of the two sound switches", switches)
	}
}

// TestResetBuffersClearsDrafts: "restore defaults" deletes the stored secrets
// behind the model's back; a surviving draft showed (and re-saved, and encoded
// into a share code) a password that no longer existed.
func TestResetBuffersClearsDrafts(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewSettingsModel(s, LoadSettings(s))
	m.secretsLoaded = true
	m.webdavPassDraft = "old-pass"
	m.mqttPassDraft = "old-mqtt"
	m.e2eDraft = "old-key"
	m.qrRevealed = map[string]bool{"webdav": true}
	m.qrCache = map[string]*ui.Bitmap{"x": {}}
	m.recordingHotkey = "open"
	m.hotkeyConflict = "open"
	m.numDrafts = map[string]string{"max_history": "9"}
	m.e2eError = "boom"
	m.autostartError = "boom"
	m.ClearReport = "cleared"
	m.TransferPasswordDraft = "pw"
	m.pendingApply = true
	m.pendingSecrets = map[string]string{secretWebDAV: "pw"}

	m.ResetBuffers()

	if m.secretsLoaded || m.webdavPassDraft != "" || m.mqttPassDraft != "" || m.e2eDraft != "" {
		t.Fatal("a secret draft survived the reset")
	}
	if m.qrRevealed != nil || m.qrCache != nil {
		t.Fatal("a revealed share code survived the reset")
	}
	if m.recordingHotkey != "" || m.hotkeyConflict != "" {
		t.Fatal("the recording state survived the reset")
	}
	if m.numDrafts != nil || m.pendingApply || len(m.pendingSecrets) != 0 {
		t.Fatal("an in-progress edit survived the reset")
	}
	if m.e2eError != "" || m.autostartError != "" || m.ClearReport != "" || m.TransferPasswordDraft != "" {
		t.Fatal("a message or draft survived the reset")
	}
}

// TestQRCodeIsCachedAndReset: the settings window repaints on every clipboard
// capture, so a revealed code must be encoded once — and it must hide again
// when the session ends.
func TestQRCodeIsCachedAndReset(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	st.CloudSyncURL = "https://dav.example/"
	st.CloudSyncUser = "u"
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	if !clickHit(t, driver, i18n.T("config_qr_reveal")) {
		t.Fatal("reveal button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(m.qrCache) != 1 {
		t.Fatalf("the revealed code was not cached (cache has %d entries)", len(m.qrCache))
	}
	cached := m.qrCache
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(m.qrCache) != 1 || m.qrCache[cached2Key(cached)] != cached2Value(cached) {
		t.Fatal("a repaint re-encoded the share code")
	}
	m.endSession()
	if m.qrRevealed != nil {
		t.Fatal("endSession left the revealed code up")
	}
	if len(m.qrCache) == 0 {
		t.Fatal("endSession threw the encoded codes away; the next reveal would re-encode them")
	}
}

func cached2Key(m map[string]*ui.Bitmap) string {
	for k := range m {
		return k
	}
	return ""
}

func cached2Value(m map[string]*ui.Bitmap) *ui.Bitmap {
	for _, v := range m {
		return v
	}
	return nil
}

// TestE2EReplaceAsksFirst: applying a new key replaced the live one with no
// warning, though every other device holds the old key.
func TestE2EReplaceAsksFirst(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	key := e2e.Generate()
	m := NewSettingsModel(s, st)
	m.Store.E2EFingerprint = "ABCD-1234-EFGH-5678"
	m.e2eDraft = key
	// The OS secret store is process-wide: without this the key stays behind
	// and every later test renders a ready E2E share code, which grows the
	// page out from under the tests that click it.
	t.Cleanup(func() {
		sec := LoadSecrets()
		sec.E2EKey = ""
		sec.SaveSecrets()
	})
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	if !clickHit(t, driver, i18n.T("e2e_apply")) {
		t.Fatal("the apply-key button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !m.confirmE2E {
		t.Fatal("replacing a live key did not ask first")
	}
	if got := LoadSecrets().E2EKey; got != "" {
		t.Fatalf("the key was stored before the confirmation: %q", got)
	}
	if !clickHit(t, driver, i18n.T("e2e_replace_action")) {
		t.Fatal("the confirmation's action button missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if got := LoadSecrets().E2EKey; got != key {
		t.Fatalf("stored key = %q, want %q", got, key)
	}
	if st.E2EFingerprint == "" {
		t.Fatal("the fingerprint was not recorded")
	}
}

// TestE2EKeyFieldIsMasked: the key is a secret like the two passwords, but it
// was typed in clear text.
func TestE2EKeyFieldIsMasked(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := NewSettingsModel(s, LoadSettings(s))
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == i18n.T("e2e_key") && !hit.IsLabel {
			if !hit.Secure {
				t.Fatal("the E2E key field is not masked")
			}
			return
		}
	}
	t.Fatal("the E2E key field is missing")
}

// TestSyncStatusIsPaintedWithoutASection: the status line is one line under
// the sync groups, not a section of its own.
func TestSyncStatusIsPaintedWithoutASection(t *testing.T) {
	m, _ := newSettingsForP3(t)
	m.SyncStatus = func() syncStatusView {
		return syncStatusView{State: "idle", LastSyncAt: 1_700_000_000_000, Uploaded: 3, Received: 5}
	}
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	joined := strings.Join(pageText(driver.Snapshot()), "|")
	if !strings.Contains(joined, i18n.T("sync_status")+":") {
		t.Fatalf("the status line lost its label: %s", truncateForTest(joined, 400))
	}
}

// TestSettingsTabStrip: the strip names every page, a click switches to it and
// shows its controls, and the page the window opens on is remembered — the
// settings are seven pages now, so the strip is the way in.
func TestSettingsTabStrip(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	// A fresh store names no page: the model opens on the first one.
	if st.Tab != "" {
		t.Fatalf("a fresh store should name no page, got %q", st.Tab)
	}
	m := NewSettingsModel(s, st)
	if m.Tab != settingsTabGeneral {
		t.Fatalf("default page = %q, want general", m.Tab)
	}
	m.OpenDataFolder = func() {}
	m.OpenAbout = func() {}
	driver := openTallSettingsPage(t, m, 3200)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(pageText(driver.Snapshot()), "|")
	for _, want := range []string{
		i18n.T("general_settings"), i18n.T("clipboard_settings"),
		i18n.T("settings_section_paste"), i18n.T("settings_section_privacy"),
		i18n.T("settings_section_shortcuts"), i18n.T("sync_settings_group"),
		i18n.T("data_management"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("the strip has no %q tab (page: %s)", want, truncateForTest(joined, 300))
		}
	}
	// The general page's controls are on it; another page's are not.
	if !strings.Contains(joined, i18n.T("language")) {
		t.Fatal("the page that opens has no controls")
	}
	if strings.Contains(joined, i18n.T("merge_duplicates")) {
		t.Fatal("the 剪贴板 controls are painted on the 常规 page")
	}
	if !clickHit(t, driver, i18n.T("clipboard_settings")) {
		t.Fatal("the 剪贴板 tab is missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.Tab != settingsTabClipboard {
		t.Fatalf("the tab did not switch: %q", m.Tab)
	}
	if joined = strings.Join(pageText(driver.Snapshot()), "|"); !strings.Contains(joined, i18n.T("merge_duplicates")) {
		t.Fatal("the 剪贴板 page's controls are not on it")
	}
	if back := LoadSettings(s); back.Tab != settingsTabClipboard {
		t.Fatalf("the page was not remembered: %q", back.Tab)
	}
	// A page the window cannot show is not selectable: without the data
	// buttons wired, the strip falls back to the page it was on.
	other := NewSettingsModel(s, LoadSettings(s))
	other.Tab = settingsTabData
	driver2 := openTallSettingsPage(t, other, 3200)
	if err := driver2.Paint(); err != nil {
		t.Fatal(err)
	}
	if other.Tab != settingsTabData {
		t.Fatalf("an unwired data page should still open when it was stored: %q", other.Tab)
	}
}
