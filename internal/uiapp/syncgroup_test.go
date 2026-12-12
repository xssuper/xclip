package uiapp

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/store"
)

// TestSyncGroupRenders: the settings page carries the whole P3 surface —
// the WebDAV group (enable, url, user, password, path, intervals, content
// prefs), the MQTT group (enable, host, port, topic, notifications), the E2E
// key panel (input + fingerprint) and the sync status line.
func TestSyncGroupRenders(t *testing.T) {
	m, s := newSettingsForP3(t)
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	joined := strings.Join(pageText(driver.Snapshot()), "|")
	for _, want := range []string{
		i18nT("sync_settings_group"),
		i18nT("cloud_sync_enable"),
		i18nT("cloud_sync_webdav_url"),
		i18nT("cloud_sync_webdav_base_path"),
		i18nT("cloud_sync_interval"),
		i18nT("cloud_sync_snapshot_interval"),
		i18nT("cloud_sync_content_scope"),
		i18nT("mqtt_enable"),
		i18nT("mqtt_server"),
		i18nT("mqtt_port"),
		i18nT("mqtt_topic"),
		i18nT("mqtt_notification_enabled"),
		i18nT("e2e_encryption"),
		i18nT("e2e_key"),
		i18nT("e2e_generate"),
		i18nT("sync_status"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("sync group missing %q (page: %s)", want, truncateForTest(joined, 400))
		}
	}
	_ = s
	_ = driver
}

// TestSyncGroupTogglesReachSettings: the enable toggles persist through the
// declared-snapshot machinery and the app's restart hook.
func TestSyncGroupTogglesReachSettings(t *testing.T) {
	m, s := newSettingsForP3(t)
	var saved int
	m.OnSave = func() { saved++ }
	driver := openSettingsOn(t, m, settingsTabSync, 0)
	// Flip 云同步 on.
	if !clickHit(t, driver, i18nT("cloud_sync_enable")) {
		t.Fatal("cloud sync switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !m.Store.CloudSyncEnabled {
		t.Fatal("cloud sync did not turn on")
	}
	if saved == 0 {
		t.Fatal("the toggle did not save")
	}
	// And off again.
	if !clickHit(t, driver, i18nT("cloud_sync_enable")) {
		t.Fatal("cloud sync switch missing on the second pass")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.Store.CloudSyncEnabled {
		t.Fatal("cloud sync did not turn off")
	}
	_ = s
}

// TestSyncStatusLineShowsEngine: with an engine attached, the settings page
// renders the status line (state + counts), not just the label.
func TestSyncStatusLineShowsEngine(t *testing.T) {
	m, _ := newSettingsForP3(t)
	m.SyncStatus = func() syncStatusView {
		return syncStatusView{State: "idle", LastSyncAt: 1_700_000_000_000, Uploaded: 3, Received: 5}
	}
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	joined := strings.Join(pageText(driver.Snapshot()), "|")
	if !strings.Contains(joined, "↑3") || !strings.Contains(joined, "↓5") {
		t.Fatalf("status counts missing: %s", truncateForTest(joined, 400))
	}
}

func newSettingsForP3(t *testing.T) (*SettingsModel, *store.Store) {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	return m, s
}

func truncateForTest(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// hitLabels collects every hit's label (the page's text, however it was
// declared: headings, field labels, switch captions).
func hitLabels(snap app.Snapshot) []string {
	out := make([]string, 0, len(snap.Hits))
	for _, h := range snap.Hits {
		if h.Label != "" {
			out = append(out, h.Label)
		}
	}
	return out
}

// openTallSettingsPage is openSettingsPage with a taller window (the P3
// groups push the page past 2400px).
func openTallSettingsPage(t *testing.T, m *SettingsModel, height int) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "设置", Width: 640, Height: height}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

// pageText is every text the page declared: the labels and the hits alike.
func pageText(snap app.Snapshot) []string {
	out := make([]string, 0, len(snap.Labels)+len(snap.Hits))
	for _, l := range snap.Labels {
		if l.Value != "" {
			out = append(out, l.Value)
		}
	}
	for _, h := range snap.Hits {
		if h.Label != "" {
			out = append(out, h.Label)
		}
	}
	return out
}

func TestSyncGroupPasswordField(t *testing.T) {
	m, s := newSettingsForP3(t)
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	// The password fields render (Secure hits carry the labels).
	joined := strings.Join(pageText(driver.Snapshot()), "|")
	if !strings.Contains(joined, i18nT("cloud_sync_webdav_password")) {
		t.Fatalf("webdav password field missing: %s", truncateForTest(joined, 300))
	}
	if !strings.Contains(joined, i18nT("mqtt_password")) {
		t.Fatal("mqtt password field missing")
	}
	// Type into the WebDAV password field and verify the secret persists — but
	// only once the edit is committed (Enter), so a half-typed password never
	// reaches the OS secret store or rebuilds the sync engine.
	for _, h := range driver.Snapshot().Hits {
		if h.Label == i18nT("cloud_sync_webdav_password") && !h.IsLabel && h.Secure {
			b := h.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := driver.Type("app-pass"); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if got := LoadSecrets().WebDAVPassword; got != "" {
		t.Fatalf("an uncommitted password reached the secret store: %q", got)
	}
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if got := LoadSecrets().WebDAVPassword; got != "app-pass" {
		t.Fatalf("webdav password = %q, want app-pass", got)
	}
	_ = s
}

func TestContentPrefsSwitchesPersist(t *testing.T) {
	// The review's important #8: the 同步内容 switches wrote the binding with
	// no changed flag, so a widening never persisted and the engine never
	// re-pulled. Each flip must save. They are inert while the group is off
	// (the master switch gates them, like the privacy kinds), so it goes on
	// first.
	m, s := newSettingsForP3(t)
	var saved int
	m.OnSave = func() { saved++ }
	driver := openSettingsOn(t, m, settingsTabSync, 6000)
	if !clickHit(t, driver, i18nT("cloud_sync_enable")) {
		t.Fatal("cloud sync switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !m.Store.CloudSyncEnabled {
		t.Fatal("cloud sync did not turn on")
	}
	if !m.Store.CloudSyncContent.Image {
		t.Fatal("image should default on")
	}
	if !clickHit(t, driver, i18nT("sync_content_image")) {
		t.Fatal("image switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.Store.CloudSyncContent.Image {
		t.Fatal("the image switch did not flip")
	}
	if saved == 0 {
		t.Fatal("the content-prefs flip did not save")
	}
	back := LoadSettings(s)
	if back.CloudSyncContent.Image {
		t.Fatal("the widened prefs did not persist")
	}
}
