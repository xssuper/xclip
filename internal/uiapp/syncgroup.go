package uiapp

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
)

// syncStatusView is the status line's data (the app adapts syncsvc.Status).
type syncStatusView struct {
	State      string
	LastSyncAt int64
	LastError  string
	Uploaded   int
	Received   int
	Skipped    int
}

// syncGroup renders the settings page's P3 surface: the WebDAV group, the
// MQTT group, the E2E key panel and the sync status line. It is called from
// SettingsModel.Page (the settings.go data group area).
func (m *SettingsModel) syncGroup(c ui.C) bool {
	changed := false
	if !m.secretsLoaded {
		sec := LoadSecrets()
		m.webdavPassDraft = sec.WebDAVPassword
		m.mqttPassDraft = sec.MqttPassword
		m.secretsLoaded = true
	}

	// ---- WebDAV sync ----
	sectionHeader(c, i18nT("sync_settings_group"))
	if m.toggle("cloudSyncEnabled", &m.Store.CloudSyncEnabled, nil) {
		changed = true
	}
	ui.Switch(c, &m.Store.CloudSyncEnabled, i18nT("cloud_sync_enable"))
	if m.textSetting(c, &m.Store.CloudSyncURL, i18nT("cloud_sync_webdav_url"), "https://dav.example.com/remote.php/dav/files/用户名", i18nT("cloud_sync_webdav_url_hint")) {
		changed = true
	}
	if m.textSetting(c, &m.Store.CloudSyncUser, i18nT("cloud_sync_webdav_username"), i18nT("cloud_sync_webdav_username_placeholder"), i18nT("cloud_sync_webdav_username_hint")) {
		changed = true
	}
	// The WebDAV password: a secret field (the value never reaches the
	// accessibility tree or the snapshot); a change persists through
	// SaveSecrets and rebuilds the engine.
	m.secretSetting(c, &m.webdavPassDraft, i18nT("cloud_sync_webdav_password"),
		i18nT("cloud_sync_webdav_password_placeholder"), func(v string) {
			sec := LoadSecrets()
			sec.WebDAVPassword = v
			sec.SaveSecrets()
			changed = true
		}, i18nT("cloud_sync_webdav_password_hint"))
	if m.textSetting(c, &m.Store.CloudSyncBasePath, i18nT("cloud_sync_webdav_base_path"), "xclip-sync", i18nT("cloud_sync_webdav_base_path_hint")) {
		changed = true
	}
	if m.numberSetting(c, &m.Store.CloudSyncIntervalSec, i18nT("cloud_sync_interval"), 5, 3600, i18nT("cloud_sync_interval_hint")) {
		changed = true
	}
	if m.numberSetting(c, &m.Store.CloudSyncSnapshotInterval, i18nT("cloud_sync_snapshot_interval"), 5, 1440, i18nT("cloud_sync_snapshot_interval_hint")) {
		changed = true
	}
	if m.contentPrefsRow(c) {
		changed = true
	}
	m.configQRPanel(c, "webdav", webdavQR(m.Store, m.webdavPassDraft),
		"webdav_share_qr_title", "webdav_share_qr_hint", "webdav_share_qr_empty")

	// ---- MQTT ----
	sectionHeader(c, i18nT("mqtt_settings"))
	if m.toggle("mqttEnabled", &m.Store.MqttEnabled, nil) {
		changed = true
	}
	ui.Switch(c, &m.Store.MqttEnabled, i18nT("mqtt_enable"))
	if m.textSetting(c, &m.Store.MqttServer, i18nT("mqtt_server"), "mqtt.example.com", i18nT("mqtt_server_hint")) {
		changed = true
	}
	if m.numberSetting(c, &m.Store.MqttPort, i18nT("mqtt_port"), 1, 65535, i18nT("mqtt_port_hint")) {
		changed = true
	}
	if m.textSetting(c, &m.Store.MqttUser, i18nT("mqtt_username"), i18nT("mqtt_username_placeholder"), i18nT("mqtt_username_hint")) {
		changed = true
	}
	m.secretSetting(c, &m.mqttPassDraft, i18nT("mqtt_password"), i18nT("mqtt_password_placeholder"), func(v string) {
		sec := LoadSecrets()
		sec.MqttPassword = v
		sec.SaveSecrets()
		changed = true
	}, i18nT("mqtt_password_hint"))
	if m.textSetting(c, &m.Store.MqttTopic, i18nT("mqtt_topic"), "xclip/xclip_…", i18nT("mqtt_topic_hint")) {
		changed = true
	}
	if m.toggle("mqttNotification", &m.Store.MqttNotification, nil) {
		changed = true
	}
	ui.Switch(c, &m.Store.MqttNotification, i18nT("mqtt_notification_enabled"))
	m.configQRPanel(c, "mqtt", mqttQR(m.Store, m.mqttPassDraft),
		"mqtt_share_qr_title", "mqtt_share_qr_hint", "mqtt_share_qr_empty")

	// ---- E2E encryption ----
	sectionHeader(c, i18nT("e2e_encryption"))
	m.e2eKeyRow(c)
	m.configQRPanel(c, "e2e", e2eQR(LoadSecrets().E2EKey),
		"e2e_share_qr_title", "e2e_share_qr_hint", "e2e_share_qr_empty")

	// ---- Status ----
	sectionHeader(c, i18nT("sync_status"))
	ui.Text(c, m.syncStatusLine()).Muted()

	return changed
}

// textSetting is one labelled text field (the label rides the field).
// textSetting is one labelled text field bound straight to the store. It
// reports whether the value changed THIS paint (the declared-snapshot pattern
// the toggles use): without that report the edit never reaches persist() nor
// the engine rebuild, so a URL/username/base-path edit was lost on restart
// and the sync engine kept the old value until something else triggered a
// rebuild. The snapshot lives on the model keyed by the field's label, which
// is unique per field on this page.
func (m *SettingsModel) textSetting(c ui.C, value *string, label, placeholder string, hint ...string) bool {
	box := ui.TextField(c, value, label, placeholder)
	applyHint(box, ui.ID(c), label, hint)
	if m.textDeclared == nil {
		m.textDeclared = map[string]string{}
	}
	key := "text:" + label
	prev, seen := m.textDeclared[key]
	m.textDeclared[key] = *value
	return seen && prev != *value
}

// secretSetting is a password field: Secure (bullets, no accessibility
// value), and `onEdit` fires on the first paint after the user edited it —
// the declared-snapshot pattern the toggles use, for a value the store keeps
// outside SQLite.
func (m *SettingsModel) secretSetting(c ui.C, value *string, label, placeholder string, onEdit func(string), hint ...string) {
	box := ui.TextField(c, value, label, placeholder).Secure()
	applyHint(box, ui.ID(c), label, hint)
	if box.Changed() && onEdit != nil {
		onEdit(*value)
	}
}

// numberSetting is one labelled integer field. It reports whether the value
// changed THIS paint (declared-snapshot pattern), so an interval/port edit
// reaches persist() and rebuilds the engine like the toggles do. The clamp is
// applied on write-back only when the parsed value differs from the store, so
// a half-typed number (e.g. "3" on the way to "30") is not yanked mid-typing.
func (m *SettingsModel) numberSetting(c ui.C, value *int, label string, lo, hi int, hint ...string) bool {
	// The field's buffer lives on the model, keyed by the label: rebuilding it
	// from *value every paint (the old `text := itoaP3(*value)`) discarded what
	// the user had typed, so a half-entered number was yanked back mid-word —
	// typing "30" in an interval whose floor is 5 produced "5" then "50". Keep
	// the draft, seed it from the store only the first time, and clamp on the
	// way INTO the store (not into the buffer) so the user's keystrokes survive.
	if m.numDrafts == nil {
		m.numDrafts = map[string]string{}
	}
	draft, ok := m.numDrafts[label]
	if !ok {
		draft = itoaP3(*value)
		m.numDrafts[label] = draft
	}
	box := ui.TextField(c, &draft, label, "")
	applyHint(box, ui.ID(c), label, hint)
	m.numDrafts[label] = draft
	n, err := atoiUI(draft)
	if err != nil {
		return false
	}
	if n < lo {
		n = lo
	}
	if n > hi {
		n = hi
	}
	if n != *value {
		*value = n
		return true
	}
	return false
}

// contentPrefsRow is the 同步内容 type filter: four switches. Each
// flip is tracked through the declared-snapshot pattern so the
// change persists and the engine rebuilds with the new prefs (the
// review's important #8: the widening re-pull never fired because
// these switches wrote the binding with no changed flag).
func (m *SettingsModel) contentPrefsRow(c ui.C) bool {
	ui.Text(c, i18nT("cloud_sync_content_scope")).Muted()
	p := &m.Store.CloudSyncContent
	changed := false
	if m.toggle("syncText", &p.Text, nil) {
		changed = true
	}
	switchWithHint(c, &p.Text, i18nT("sync_content_text"), i18nT("sync_content_text_hint"))
	if m.toggle("syncImage", &p.Image, nil) {
		changed = true
	}
	switchWithHint(c, &p.Image, i18nT("sync_content_image"), i18nT("sync_content_image_hint"))
	if m.toggle("syncFile", &p.FilePath, nil) {
		changed = true
	}
	switchWithHint(c, &p.FilePath, i18nT("sync_content_file"), i18nT("sync_content_file_hint"))
	// The Emoji switch is gone: it gated the "emoji_sync" content type, but no
	// producer ever emits one and applyRemoteChanges has no merge branch for
	// it — the switch spun on nothing (the audit's dead-end finding). TieZ
	// carries emoji favourites through a real op pipeline (check_and_create_
	// emoji_sync_op + merge_remote_emojis); XClip's favourites are content-
	// addressed FILES under emoji_favorites/, so syncing them means syncing the
	// files too, which the settings path does not carry. Cut rather than build
	// that pipeline for a non-core feature; the wire type and ContentPrefs.Emoji
	// stay for compatibility, and re-enabling is a producer + merge branch away.
	return changed
}

// e2eKeyRow is the key panel: the input plus the fingerprint of the current
// key (the key itself lives in the OS secret store).
func (m *SettingsModel) e2eKeyRow(c ui.C) {
	ui.Text(c, i18nT("e2e_key")).Muted()
	draft := m.e2eDraft
	ui.TextField(c, &draft, i18nT("e2e_key"), i18nT("e2e_key_placeholder"))
	m.e2eDraft = draft
	ui.Text(c, i18nT("e2e_fingerprint")+": "+m.Store.E2EFingerprint).Muted()
	if ui.Button(c, i18nT("e2e_generate")).Clicked() {
		m.generateE2EKey()
	}
	if ui.Button(c, i18nT("confirm")).Clicked() && strings.TrimSpace(draft) != "" {
		if m.applyE2EKey(draft) {
			// The key changed: persist so onSettingsSaved rebuilds the
			// engine with it (the fingerprint alone would lie).
			m.persist()
			m.e2eError = ""
		} else {
			// An invalid key used to do nothing at all — the user could not tell
			// a format error from a missed click. Say so next to the field.
			m.e2eError = i18nT("e2e_invalid")
		}
	}
	if m.e2eError != "" {
		ui.Text(c, m.e2eError).Muted().FontSize(12)
	}
}

func itoaP3(n int) string { return strconv.Itoa(n) }

func (m *SettingsModel) syncStatusLine() string {
	if m.SyncStatus == nil {
		return i18nT("sync_status_disabled")
	}
	st := m.SyncStatus()
	switch st.State {
	case "disabled":
		return i18nT("sync_status_disabled")
	case "syncing":
		return i18nT("sync_status_syncing")
	case "error":
		return i18nT("sync_status_error") + ": " + st.LastError
	case "idle":
		line := i18nT("sync_status_idle")
		if st.LastSyncAt > 0 {
			line += " · " + i18nT("sync_status_last") + ": " + formatTimeMS(st.LastSyncAt)
		}
		line += " ↑" + strconv.Itoa(st.Uploaded) + " ↓" + strconv.Itoa(st.Received)
		if st.Skipped > 0 {
			line += " ⚠" + strconv.Itoa(st.Skipped)
		}
		return line
	}
	return ""
}
