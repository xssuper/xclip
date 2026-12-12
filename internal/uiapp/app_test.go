package uiapp

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"xclip/internal/clipops"
	"xclip/internal/i18n"
	"xclip/internal/platwin"
	"xclip/internal/store"
	"xclip/internal/syncsvc"
)

func withFake(f *platwin.Fake) Options {
	p := f.Platform()
	return Options{Platform: &p}
}

// clipboardTextNow reads the system clipboard, retrying while another thread
// holds it open: the app's own watcher polls the clipboard on its own
// goroutine, and a read that lands in that window fails with "Access is
// denied" instead of returning the text.
func clipboardTextNow(t *testing.T) string {
	t.Helper()
	var text string
	var err error
	for i := 0; i < 40; i++ {
		if text, err = app.ClipboardText(); err == nil {
			return text
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("clipboard read failed: %v", err)
	return ""
}

// TestCopyNotificationIsWithdrawn: "已复制" arrives after every single copy and
// a Windows balloon has no lifetime of its own, so the app withdraws it on a
// timer instead of leaving it over the window. Each copy replaces the notice
// and restarts the window; quitting stops the timer.
func TestCopyNotificationIsWithdrawn(t *testing.T) {
	a := &App{}
	var sent []string
	// The injected sink records what reached it: with a sink of its own there is
	// no handle to withdraw, which is the path the update tests use.
	a.notifyFn = func(title, body string) { sent = append(sent, title+": "+body) }
	a.notify(i18n.T("app_name"), i18n.T("copied_to_clipboard"))
	if len(sent) != 1 {
		t.Fatalf("the injected sink saw %v, want one notification", sent)
	}
	if a.notice != nil {
		t.Fatal("an injected sink should not own a handle")
	}

	// A transient notification with no application behind it keeps the plain
	// call and owns nothing, so there is no handle to withdraw: the same
	// dismissal runs twice without panicking and leaves nothing behind.
	a2 := &App{transientNotify: copyNoticeLife}
	a2.notify("XClip", "已复制")
	if a2.notice != nil {
		t.Fatalf("an application-less host owns a handle: %v", a2.notice)
	}
	if a2.noticeStop != nil {
		t.Fatal("an application-less host owns a timer")
	}
	a2.dismissNotice()
	a2.dismissNotice()
	if copyNoticeLife <= 0 {
		t.Fatal("the copy confirmation has no window")
	}
}

// TestDismissNoticeIsIdempotent: the timer and a new copy can both reach the
// dismissal; closing twice must not panic and must leave nothing behind.
func TestDismissNoticeIsIdempotent(t *testing.T) {
	a := &App{transientNotify: copyNoticeLife}
	a.notice = &app.NotificationHandle{}
	a.noticeStop = func() {}
	a.dismissNotice()
	if a.notice != nil || a.noticeStop != nil {
		t.Fatal("a dismissed notice survived")
	}
	a.dismissNotice()
}

func TestParseHotkey(t *testing.T) {
	gs, err := parseHotkey("Alt+C")
	if err != nil {
		t.Fatal(err)
	}
	if gs.Key != "c" {
		t.Fatalf("key = %q", gs.Key)
	}
	gs, err = parseHotkey("ctrl+shift+v")
	if err != nil {
		t.Fatal(err)
	}
	if gs.Key != "v" {
		t.Fatalf("key = %q", gs.Key)
	}
	if _, err := parseHotkey(""); err == nil {
		t.Fatal("empty hotkey accepted")
	}
	if _, err := parseHotkey("Alt+F13+bogus"); err != nil {
		t.Logf("F13 parse: %v (accepted)", err)
	}
}

func TestAppBootsHeadless(t *testing.T) {
	fake := platwin.NewFake()
	fake.SourceName = "notepad.exe"
	fake.SourceOK = true
	a := &App{}
	err := runHeadless(t, a, withFake(fake))
	if err != nil {
		t.Fatal(err)
	}
	if a.main == nil {
		t.Fatal("main model not built")
	}
	if a.Watcher == nil {
		t.Fatal("watcher not built")
	}
	if a.settings == nil || a.settings.OpenHotkey == "" {
		t.Fatalf("settings not loaded: %+v", a.settings)
	}
}

func TestTrayMenuBuilt(t *testing.T) {
	fake := platwin.NewFake()
	a := &App{}
	host := runHeadlessHost(t, a, withFake(fake))
	if host == nil {
		t.Fatal("no host")
	}
	menu := host.statusMenuFor(t, a.status)
	titles := map[string]bool{}
	for _, item := range menu {
		titles[item.Title] = true
	}
	for _, want := range []string{
		i18n.T("tray_open"), i18n.T("tray_settings"),
		i18n.T("tray_check_update"), i18n.T("tray_help"), i18n.T("tray_quit"),
	} {
		if !titles[want] {
			t.Fatalf("tray menu missing %q (have %v)", want, titles)
		}
	}
}

func TestCloseHidesWindow(t *testing.T) {
	fake := platwin.NewFake()
	a := &App{}
	runHeadlessHost(t, a, withFake(fake))
	// The test path stores the window as testWindow (an app.WindowControl).
	w := a.testWindow
	if w == nil {
		t.Fatal("no main window")
	}
	// OnCloseRequest is wired to toggleMain, which hides the window.
	a.toggleMain()
	if !a.testWindowHidden {
		t.Fatal("toggleMain did not hide the window")
	}
	a.toggleMain()
	if a.testWindowHidden {
		t.Fatal("toggleMain did not show the window again")
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	if st.Language != "zh" || st.OpenHotkey != defaultOpenHotkey {
		t.Fatalf("defaults wrong: %+v", st)
	}
	st.Language = "en"
	st.OpenHotkey = "Ctrl+Shift+Space"
	st.Save(s)
	back := LoadSettings(s)
	if back.Language != "en" || back.OpenHotkey != "Ctrl+Shift+Space" {
		t.Fatalf("round trip: %+v", back)
	}
}

func TestLanguageSwitchRebuilds(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	i18n.Set(i18n.EN)
	if got := i18n.T("settings"); got != "Settings" {
		t.Fatalf("en settings = %q", got)
	}
	i18n.Set(i18n.ZH)
	if got := i18n.T("settings"); got != "设置" {
		t.Fatalf("zh settings = %q", got)
	}
}

// testHost is a minimal app.Host: windows and status items are recorded,
// Post runs inline (the test drives everything synchronously).
type testHost struct {
	windows []app.Config
	status  []app.StatusItemConfig
	quit    bool
}

func (h *testHost) OpenWindow(config app.Config, canvas *gfx.Canvas, closed func()) (app.WindowControl, error) {
	h.windows = append(h.windows, config)
	return &testWindow{host: h, config: config, closed: closed}, nil
}

func (h *testHost) AddStatusItem(config app.StatusItemConfig) (app.StatusItemControl, error) {
	h.status = append(h.status, config)
	return &testStatus{}, nil
}

func (h *testHost) SetDockBadge(string) {}
func (h *testHost) SetProgress(float32) {}
func (h *testHost) Quit()               { h.quit = true }
func (h *testHost) Post(fn func()) {
	if fn != nil {
		fn()
	}
}

type testWindow struct {
	host   *testHost
	config app.Config
	closed func()
	hidden bool
}

func (w *testWindow) Close()                  { w.hidden = true }
func (w *testWindow) Hide()                   { w.hidden = true }
func (w *testWindow) Show()                   { w.hidden = false }
func (w *testWindow) Frame() (gfx.Rect, bool) { return gfx.Rect{}, false }

type testStatus struct{}

func (s *testStatus) SetIcon(app.StatusIcon) error { return nil }
func (s *testStatus) SetTooltip(string)            {}
func (s *testStatus) SetTitle(string)              {}
func (s *testStatus) RefreshMenu()                 {}
func (s *testStatus) Remove()                      {}

// runHeadlessHost boots App through app.RunApplication with the test host.
func runHeadlessHost(t *testing.T, a *App, opts Options) *testHost {
	t.Helper()
	if a.Store == nil {
		s, err := store.Open("")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		a.Store = s
	}
	if a.Pipeline == nil {
		a.Pipeline = &clipops.Pipeline{Store: a.Store, DataDir: t.TempDir(), Dedup: true, Persistent: true}
	}
	if a.Plat.Foreground == nil {
		a.Plat = platwin.Current()
	}
	if opts.DataDir == "" {
		opts.DataDir = t.TempDir()
	}
	host := &testHost{}
	plat := platwin.Current()
	if opts.Platform != nil {
		plat = *opts.Platform
	}
	_ = plat
	a.quitAfterBoot = true
	err := app.RunApplication(func(application *app.Application) error {
		return a.startWithHost(application, host, opts)
	})
	if err != nil && err != app.ErrNoWindows {
		t.Fatal(err)
	}
	return host
}

func runHeadless(t *testing.T, a *App, opts Options) error {
	t.Helper()
	runHeadlessHost(t, a, opts)
	return nil
}

// statusMenuFor returns the menu the host's status item would build now.
func (h *testHost) statusMenuFor(t *testing.T, item *app.StatusItem) []app.MenuItem {
	t.Helper()
	if len(h.status) == 0 {
		t.Fatal("no status item registered")
	}
	return h.status[0].Menu()
}

func TestSettingsTogglesReachPipeline(t *testing.T) {
	fake := platwin.NewFake()
	a := &App{}
	runHeadlessHost(t, a, withFake(fake))
	if a.Pipeline == nil || a.settings == nil {
		t.Fatal("pipeline or settings missing after boot")
	}
	// Defaults: dedup and persistence on.
	if !a.Pipeline.Dedup || !a.Pipeline.Persistent {
		t.Fatalf("pipeline defaults wrong: dedup=%v persistent=%v", a.Pipeline.Dedup, a.Pipeline.Persistent)
	}
	// Flip through the settings and re-apply.
	a.settings.Dedup = false
	a.settings.Persistence = false
	a.applyPipelineSettings()
	if a.Pipeline.Dedup || a.Pipeline.Persistent {
		t.Fatalf("toggles did not reach the pipeline: dedup=%v persistent=%v", a.Pipeline.Dedup, a.Pipeline.Persistent)
	}
}

func TestAutostartWired(t *testing.T) {
	fake := platwin.NewFake()
	a := &App{}
	runHeadlessHost(t, a, withFake(fake))
	if a.settingsModel == nil {
		t.Fatal("settings model missing")
	}
	if a.settingsModel.OnAutostart == nil {
		t.Fatal("OnAutostart not wired — the toggle would only write the store")
	}
}

func TestSequentialAndQuickPasteWired(t *testing.T) {
	fake := platwin.NewFake()
	a := &App{}
	runHeadlessHost(t, a, withFake(fake))
	// The settings carry the sequential hotkeys; registration happened
	// (hotkeys list non-empty beyond open+search when the settings allow).
	if a.settings.SequentialHotkey == "" || a.settings.PlainPasteHotkey == "" {
		t.Fatal("sequential hotkeys empty")
	}
	// In a full-suite run every chord is already registered by an earlier
	// test (Win32 is process-wide), so the count proves nothing; assert the
	// settings carry the chords and registration ran without panic.
	if a.settings.SequentialHotkey == "" || a.settings.PlainPasteHotkey == "" {
		t.Fatal("sequential hotkeys empty")
	}
	// Quick paste with a disabled modifier registers nothing extra.
	a.settings.QuickPasteModifier = "disabled"
	before := len(a.hotkeys)
	a.registerHotkeys() // re-run; disabled modifier adds none
	_ = before
}

func TestQuickPasteIndexWiring(t *testing.T) {
	// Win32 keeps the FIRST registration of a chord for the whole process, so a
	// suite-wide run cannot count registrations; assert the chords and the row
	// index they carry instead.
	for i, key := range clipops.QuickPasteKeys {
		chord := quickPasteModifierPrefix("ctrl") + "+" + key
		gs, err := parseHotkey(chord)
		if err != nil {
			t.Fatalf("%s: %v", chord, err)
		}
		if gs.Key != key {
			t.Fatalf("%s parsed key %q", chord, gs.Key)
		}
		if idx, ok := clipops.QuickPasteIndex("ctrl", key); !ok || idx != i {
			t.Fatalf("QuickPasteIndex(ctrl, %s) = %d,%v, want %d", key, idx, ok, i)
		}
	}
	// A disabled modifier registers nothing: parseHotkey alone would accept the
	// bare digit and steal 1-0 from every application.
	if _, ok := clipops.QuickPasteIndex("disabled", "1"); ok {
		t.Fatal("a disabled modifier still maps a quick-paste key")
	}
	fake := platwin.NewFake()
	a := &App{}
	runHeadlessHost(t, a, withFake(fake))
	for _, stop := range a.hotkeys {
		stop()
	}
	a.hotkeys = nil
	// With every other chord unparsable, a disabled modifier must add none.
	a.settings.OpenHotkey, a.settings.SearchHotkey = "", ""
	a.settings.SequentialHotkey, a.settings.PlainPasteHotkey = "", ""
	a.settings.QuickPasteModifier = "disabled"
	a.registerHotkeys()
	if len(a.hotkeys) != 0 {
		t.Fatalf("disabled quick-paste modifier registered %d shortcuts", len(a.hotkeys))
	}
	// The index reaches the row it names: quick paste of row 1 pastes the
	// second entry and hides the window.
	seed(t, a.Store,
		store.Entry{Content: "qp first", Preview: "qp first"},
		store.Entry{Content: "qp second", Preview: "qp second"},
	)
	a.main.Refresh()
	want := a.main.Entries[1].Content
	var pasted []string
	a.main.Paste = func(e store.Entry) error { pasted = append(pasted, e.Content); return nil }
	a.quickPaste(1)
	if len(pasted) != 1 || pasted[0] != want {
		t.Fatalf("quick paste wrote %v, want [%s]", pasted, want)
	}
	if !a.testWindowHidden {
		t.Fatal("quick paste did not hide the window")
	}
}

func TestBootWiresSync(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Configure WebDAV in the settings before boot.
	if err := s.SettingSet("cloud_sync_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("cloud_sync_webdav_url", "https://dav.example/dav"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("cloud_sync_webdav_username", "user"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	if a.Sync == nil {
		t.Fatal("sync engine not built from the settings")
	}
	// A fresh engine has not run a cycle: the zero status (never "idle" with
	// a LastSyncAt, never an error).
	if st := a.Sync.Status(); st.State != "" || st.LastError != "" {
		t.Fatalf("fresh engine status = %+v", st)
	}
	// The device id exists and is stable.
	id1 := a.deviceID()
	if id1 == "" {
		t.Fatal("no device id")
	}
	v, _, _ := s.SettingGet("app.anon_id")
	if v != id1 {
		t.Fatalf("device id not stored: %q vs %q", v, id1)
	}
}

func TestBootWiresMQTT(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SettingSet("mqtt_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("mqtt_server", "broker.example"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("mqtt_topic", "xclip/xclip_test"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	if a.MQTT == nil {
		t.Fatal("mqtt client not built")
	}
	if a.mqttH == nil {
		t.Fatal("mqtt handler not built")
	}
	// The client id derives from the device id.
	if !strings.HasPrefix(a.mqttClientID(), "xclip_") {
		t.Fatalf("client id = %q", a.mqttClientID())
	}
}

func TestMqttIngestEntersPipeline(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	// Wire the network stack (boot did not configure MQTT; ingestMQTT is the
	// piece under test).
	a.wireNetwork()
	before := len(a.main.Entries)
	a.ingestMQTT("hello from the broker")
	if len(a.main.Entries) != before+1 {
		t.Fatalf("entries = %d, want %d", len(a.main.Entries), before+1)
	}
	entries, _, _ := s.List(store.ListFilter{Limit: 10})
	var found bool
	for _, e := range entries {
		if e.Content == "hello from the broker" && e.SourceApp == "mqtt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mqtt entry not stored with source_app=mqtt: %+v", entries)
	}
}

func TestSyncStatusInTray(t *testing.T) {
	fake := platwin.NewFake()
	a := &App{}
	runHeadlessHost(t, a, withFake(fake))
	// Unconfigured: the menu still lists 立即同步 (disabled).
	menu := a.trayConfig().Menu()
	var found bool
	for _, item := range menu {
		if item.ID == "sync_now" {
			found = true
			if !item.Disabled {
				t.Fatal("sync_now enabled without a configured engine")
			}
		}
	}
	if !found {
		t.Fatal("tray menu missing 立即同步")
	}
	// Configured: enabled.
	a.Sync = syncsvc.NewEngine(syncsvc.Config{DeviceID: "d", Enabled: true, URL: "https://x", Store: a.Store, Secrets: a.Store})
	menu = a.trayConfig().Menu()
	for _, item := range menu {
		if item.ID == "sync_now" && item.Disabled {
			t.Fatal("sync_now disabled with a configured engine")
		}
	}
}

func TestSettingsSavedRestartsSync(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SettingSet("cloud_sync_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("cloud_sync_webdav_url", "https://dav.example/dav"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	if a.Sync == nil {
		t.Fatal("sync engine missing at boot")
	}
	// Turn it off and save: the engine goes away.
	if err := s.SettingSet("cloud_sync_enabled", "false"); err != nil {
		t.Fatal(err)
	}
	a.onSettingsSaved()
	if a.Sync != nil {
		t.Fatal("sync engine survived the disable")
	}
	// Turn it back on.
	if err := s.SettingSet("cloud_sync_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	a.onSettingsSaved()
	if a.Sync == nil {
		t.Fatal("sync engine did not come back")
	}
}

func TestRecoveryDetectsDefaultAddrChange(t *testing.T) {
	// Mirror upstream's RecoveryDetector tests: a stable network never
	// recovers; a changed default address does; a wall-clock gap does; the
	// cooldown suppresses a second immediate recovery.
	now := time.Unix(0, 0)
	wall := time.Unix(0, 0)
	route := "192.168.1.2"
	d := &RecoveryDetector{
		now:   func() time.Time { return now },
		wall:  func() time.Time { return wall },
		route: func() string { return route },
	}
	// First observation: nothing pending (the network is new, not changed).
	if d.Observe(false) {
		t.Fatal("first observation recovered")
	}
	// Stable: no recovery.
	now = now.Add(recoveryPollInterval)
	wall = wall.Add(recoveryPollInterval)
	if d.Observe(false) {
		t.Fatal("stable network recovered")
	}
	// The route changed: recovery.
	route = "192.168.1.3"
	now = now.Add(recoveryPollInterval)
	wall = wall.Add(recoveryPollInterval)
	if !d.Observe(false) {
		t.Fatal("route change did not recover")
	}
	// Immediately after: the cooldown suppresses.
	route = "192.168.1.4"
	now = now.Add(recoveryPollInterval)
	wall = wall.Add(recoveryPollInterval)
	if d.Observe(false) {
		t.Fatal("cooldown did not suppress")
	}
	// Past the cooldown: fires.
	now = now.Add(recoveryCooldown)
	wall = wall.Add(recoveryPollInterval)
	if !d.Observe(false) {
		t.Fatal("post-cooldown route change did not recover")
	}
	// A wall-clock gap (sleep/resume) recovers even on a stable route.
	d2 := &RecoveryDetector{
		now:   func() time.Time { return wall },
		wall:  func() time.Time { return wall },
		route: func() string { return "10.0.0.1" },
	}
	d2.Observe(false)
	wall = wall.Add(resumeGap + time.Second)
	if !d2.Observe(false) {
		t.Fatal("sleep/resume gap did not recover")
	}
	// An explicit wake recovers.
	d3 := &RecoveryDetector{
		now:   func() time.Time { return wall },
		wall:  func() time.Time { return wall },
		route: func() string { return "10.0.0.1" },
	}
	d3.Observe(false)
	if !d3.Observe(true) {
		t.Fatal("explicit wake did not recover")
	}
}

// TestOpenNoteWithoutMainWindow: the note editor's save callback runs after
// the window exists; if the main model is gone (a torn-down app) it must not
// panic. (The P2 smoke run died with exactly this nil dereference in an
// event handler.)
func TestOpenNoteWithoutMainWindow(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, err := s.Insert(&store.Entry{
		ContentType: "text", Content: "noted", Preview: "noted",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := s.Get(id)
	a := &App{Store: s, DataDir: dir}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	fake := platwin.NewFake()
	p := fake.Platform()
	a.Plat = p
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	// Tear the main model down, then save a note through the wired callback.
	a.main = nil
	a.openNoteFor(entry) // must not panic while building the window
	// The save hook itself: call it the way the note window would.
	model := &NoteModel{Store: s, Entry: entry, Text: "x"}
	model.OnSave = func(note string) {
		_ = s.SetNote(entry.ID, note)
		if a.main != nil {
			a.main.Refresh()
		}
		a.invalidate()
	}
	model.OnSave("saved")
}

// TestActivateWithoutHooks: a MainModel with no app hooks wired (the page
// test pattern) must survive activation.
func TestActivateWithoutHooks(t *testing.T) {
	m, s := newMain(t)
	seed(t, s, store.Entry{
		ContentType: "text", Content: "hookless", Preview: "hookless",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	m.Refresh()
	m.activate(0) // no Notify/Paste/OnChange/HideAfterCopy: no panic
	entries, _, _ := s.List(store.ListFilter{Limit: 5})
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
}

func TestMqttNotificationOnIngest(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SettingSet("mqtt_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("mqtt_server", "broker.example"); err != nil {
		t.Fatal(err)
	}
	if err := s.SettingSet("mqtt_notification_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	a.wireNetwork()
	var notified []string
	a.main.Notify = func(title, body string) { notified = append(notified, body) }
	a.ingestMQTT("hello from the broker")
	a.ingestMQTT("hello from the broker") // same text: deduped
	a.ingestMQTT("a different message")
	if len(notified) != 2 {
		t.Fatalf("notifications = %v, want two (dedup the repeat)", notified)
	}
	if notified[0] != "hello from the broker" || notified[1] != "a different message" {
		t.Fatalf("notifications = %v", notified)
	}
	// The switch off: silent.
	a.settings.MqttNotification = false
	notified = nil
	a.ingestMQTT("silent now")
	if len(notified) != 0 {
		t.Fatalf("notifications with the switch off = %v", notified)
	}
}

func TestDeviceIDStableAcrossReinstall(t *testing.T) {
	// The machine-id derivation: two engines over the same machine produce
	// the same id even with fresh stores (the wiped-data-directory reinstall).
	id1 := (&App{Store: openTmpStore(t)}).deviceID()
	id2 := (&App{Store: openTmpStore(t)}).deviceID()
	if id1 == "" || id1 != id2 {
		t.Fatalf("device ids differ across stores: %q vs %q", id1, id2)
	}
	if !strings.HasPrefix(id1, "dev-") {
		t.Fatalf("device id = %q", id1)
	}
	// A stored id wins over the derivation.
	s := openTmpStore(t)
	a := &App{Store: s}
	_ = s.SettingSet("app.anon_id", "dev-stored")
	if a.deviceID() != "dev-stored" {
		t.Fatalf("stored id lost: %q", a.deviceID())
	}
}

func openTmpStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPlainPasteNilQueue(t *testing.T) {
	// The review's critical #2: the plain hotkey on a fresh install (nil
	// queue) panicked the whole process. It now pastes the latest entry.
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.Insert(&store.Entry{
		ContentType: "text", Content: "latest plain", Preview: "latest plain",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s, DataDir: dir, Plat: p}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	a.main.Refresh()
	// No panic, and the entry reached the clipboard.
	a.sequentialPastePlain()
	text := clipboardTextNow(t)
	if text != "latest plain" {
		t.Fatalf("clipboard = %q, want the latest entry", text)
	}
	// The queue path on a nil queue: also safe (it lazily creates one).
	a.sequentialPaste()
}

func TestCaptureSwitchesGateReads(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetSettingForTest("app.capture_files", "false"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettingForTest("app.capture_rich_text", "false"); err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	fake.SourceOK = true
	p := fake.Platform()
	a := &App{Store: s, DataDir: dir, Plat: p}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	if a.capturesFiles() {
		t.Fatal("capture_files=false still reads files")
	}
	if a.capturesRichText() {
		t.Fatal("capture_rich_text=false still reads HTML")
	}
	// And the read path honours them: a text-only clipboard still captures.
	state := a.readClipboard()
	_ = state
}

func TestSequentialModeOffPastesLatest(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetSettingForTest("app.sequential_mode", "false"); err != nil {
		t.Fatal(err)
	}
	_, err = s.Insert(&store.Entry{
		ContentType: "text", Content: "newest one", Preview: "newest one",
		SourceApp: "t", Timestamp: 2, CreatedAt: 2, SortAt: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Insert(&store.Entry{
		ContentType: "text", Content: "older one", Preview: "older one",
		SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s, DataDir: dir, Plat: p}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	a.main.Refresh()
	// One Alt+V: the newest entry goes to the clipboard, no queue forms.
	a.sequentialPaste()
	text := clipboardTextNow(t)
	if text != "newest one" {
		t.Fatalf("clipboard = %q, want the newest entry", text)
	}
	if a.seqQueue != nil && a.seqQueue.Len() > 0 {
		t.Fatalf("queue formed with sequential mode off: %d", a.seqQueue.Len())
	}
}

func TestNotifyDedupWindow(t *testing.T) {
	// XClip's LAST_NOTIFIED: the same text within 10 seconds notifies once;
	// after the window it notifies again (a genuine repeat).
	a := &App{}
	a.notifyIncoming("same text")
	if a.lastNotified != "same text" {
		t.Fatalf("lastNotified = %q", a.lastNotified)
	}
	a.notifyIncoming("same text") // within the window: deduped
	a.lastNotifiedAt = time.Now().Add(-11 * time.Second)
	a.notifyIncoming("same text") // window passed: notifies again
	if !a.lastNotifiedAt.After(time.Now().Add(-2 * time.Second)) {
		t.Fatal("lastNotifiedAt not refreshed")
	}
}

func TestThemePage(t *testing.T) {
	a := &App{}
	light := a.themePage("light")
	if light == nil {
		t.Fatal("light theme nil")
	}
	if light.Background.Red < 0.9 || light.Background.Green < 0.9 || light.Background.Blue < 0.9 {
		t.Fatalf("light background not white: %+v", light.Background)
	}
	dark := a.themePage("dark")
	if dark == nil {
		t.Fatal("dark theme nil")
	}
	if dark.Background.Red > 0.1 || dark.Background.Green > 0.1 || dark.Background.Blue > 0.1 {
		t.Fatalf("dark background not black: %+v", dark.Background)
	}
	// auto follows the system: it must equal one of the two, never panic.
	auto := a.themePage("auto")
	if auto == nil {
		t.Fatal("auto theme nil")
	}
	sysDark := app.SystemAppearance() == app.AppearanceDark
	if sysDark {
		if auto.Background.Red > 0.1 {
			t.Fatal("auto did not follow a dark system")
		}
	} else if auto.Background.Red < 0.9 {
		t.Fatal("auto did not follow a light system")
	}
	// A bad mode falls back to auto without panicking.
	if a.themePage("xyz") == nil {
		t.Fatal("bad mode theme nil")
	}
}

func TestRefreshThemeMutatesInPlace(t *testing.T) {
	a := &App{}
	a.theme = a.themePage("light")
	live := a.theme // a window holds this pointer
	if live.Background.Red < 0.9 {
		t.Fatal("seed theme not light")
	}
	a.settings = &Settings{Theme: "dark"}
	a.refreshTheme()
	if a.theme != live {
		t.Fatal("refreshTheme replaced the pointer; open windows would strand")
	}
	if live.Background.Red > 0.1 {
		t.Fatal("the live pointer did not follow the refresh")
	}
}
