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
		// The share code reads the stored key, not the input's draft: reading
		// the secret store on every paint made the page's height depend on
		// when the store answered, so the controls moved under a click.
		m.e2eKey = sec.E2EKey
		m.secretsLoaded = true
	}

	// ---- WebDAV sync ----
	sectionHeader(c, i18nT("sync_settings_group"))
	if m.toggle("cloudSyncEnabled", &m.Store.CloudSyncEnabled, nil) {
		changed = true
	}
	// The configuration stays editable while the group is off (a user fills it
	// in before enabling); only the controls that act while it is on — the
	// content types — go inert, like the privacy kinds do.
	webdavOn := m.Store.CloudSyncEnabled
	switchRow(c, &m.Store.CloudSyncEnabled, i18nT("cloud_sync_enable"), i18nT("cloud_sync_enable_hint"))
	m.textSetting(c, &m.Store.CloudSyncURL, i18nT("cloud_sync_webdav_url"), i18nT("cloud_sync_webdav_url_placeholder"), i18nT("cloud_sync_webdav_url_hint"))
	m.textSetting(c, &m.Store.CloudSyncUser, i18nT("cloud_sync_webdav_username"), i18nT("cloud_sync_webdav_username_placeholder"), i18nT("cloud_sync_webdav_username_hint"))
	// The WebDAV password: a secret field (the value is masked). The edit is
	// written to the OS secret store when it is committed, not per keystroke.
	m.secretSetting(c, &m.webdavPassDraft, i18nT("cloud_sync_webdav_password"),
		i18nT("cloud_sync_webdav_password_placeholder"), secretWebDAV, i18nT("cloud_sync_webdav_password_hint"))
	m.textSetting(c, &m.Store.CloudSyncBasePath, i18nT("cloud_sync_webdav_base_path"), "xclip-sync", i18nT("cloud_sync_webdav_base_path_hint"))
	m.numberSetting(c, &m.Store.CloudSyncIntervalSec, i18nT("cloud_sync_interval"), 5, 3600, i18nT("cloud_sync_interval_hint"))
	m.numberSetting(c, &m.Store.CloudSyncSnapshotInterval, i18nT("cloud_sync_snapshot_interval"), 5, 1440, i18nT("cloud_sync_snapshot_interval_hint"))
	if m.contentPrefsRow(c, webdavOn) {
		changed = true
	}
	m.configQRPanel(c, "webdav", webdavQR(m.Store, m.webdavPassDraft),
		"webdav_share_qr_title", "webdav_share_qr_hint", "webdav_share_qr_empty")

	// ---- MQTT ----
	sectionHeader(c, i18nT("mqtt_settings"))
	if m.toggle("mqttEnabled", &m.Store.MqttEnabled, nil) {
		changed = true
	}
	switchRow(c, &m.Store.MqttEnabled, i18nT("mqtt_enable"), i18nT("mqtt_enable_hint"))
	m.textSetting(c, &m.Store.MqttServer, i18nT("mqtt_server"), "mqtt.example.com", i18nT("mqtt_server_hint"))
	m.numberSetting(c, &m.Store.MqttPort, i18nT("mqtt_port"), 1, 65535, i18nT("mqtt_port_hint"))
	m.textSetting(c, &m.Store.MqttUser, i18nT("mqtt_username"), i18nT("mqtt_username_placeholder"), i18nT("mqtt_username_hint"))
	m.secretSetting(c, &m.mqttPassDraft, i18nT("mqtt_password"), i18nT("mqtt_password_placeholder"), secretMQTT, i18nT("mqtt_password_hint"))
	m.textSetting(c, &m.Store.MqttTopic, i18nT("mqtt_topic"), "xclip/xclip_…", i18nT("mqtt_topic_hint"))
	if m.toggle("mqttNotification", &m.Store.MqttNotification, nil) {
		changed = true
	}
	switchRow(c, &m.Store.MqttNotification, i18nT("mqtt_notification_enabled"), i18nT("mqtt_notification_enabled_hint"))
	m.configQRPanel(c, "mqtt", mqttQR(m.Store, m.mqttPassDraft),
		"mqtt_share_qr_title", "mqtt_share_qr_hint", "mqtt_share_qr_empty")

	// ---- E2E encryption ----
	sectionHeader(c, i18nT("e2e_encryption"))
	m.e2eKeyRow(c)
	m.configQRPanel(c, "e2e", e2eQR(m.e2eKey),
		"e2e_share_qr_title", "e2e_share_qr_hint", "e2e_share_qr_empty")

	// ---- Status ----
	// One line under the groups rather than a section of its own: a heading
	// and a divider for a single line pushed everything below it off screen.
	ui.Text(c, i18nT("sync_status")+": "+m.syncStatusLine()).Muted()
	if m.SyncStatus != nil {
		if st := m.SyncStatus(); st.State == "error" && st.LastError != "" {
			// The engine's own words, on their own line: they are not translated
			// and must not read as part of the status label.
			ui.Text(c, i18nT("sync_status_engine_error")).Muted().FontSize(11)
			ui.Text(c, st.LastError).Muted().FontSize(11)
		}
	}

	return changed
}

// textSetting is one labelled text field bound straight to the store. The
// edit is written to the store at once, so nothing is lost, but the app is
// only asked to re-apply the settings when the edit is committed: Enter in
// the field, another control changing, or the window closing.
func (m *SettingsModel) textSetting(c ui.C, value *string, label, placeholder, hint string) {
	fieldRow(c, label, hint, func() {
		box := ui.TextField(c, value, label, placeholder)
		if m.textDeclared == nil {
			m.textDeclared = map[string]string{}
		}
		key := "text:" + label
		prev, seen := m.textDeclared[key]
		m.textDeclared[key] = *value
		if seen && prev != *value {
			m.saveOnly()
			m.pendingApply = true
		}
		if box.Submitted() {
			m.apply()
		}
	})
}

// secretSetting is a password field: Secure (bullets), and the edit waits on
// the model until it is committed — a half-typed password must not reach the
// OS secret store, and must not rebuild the sync engine on every keystroke.
// account names the secret-store account; "" keeps the value a plain draft
// (the transfer password, which is only read when a button is clicked).
func (m *SettingsModel) secretSetting(c ui.C, value *string, label, placeholder, account, hint string) {
	fieldRow(c, label, hint, func() {
		box := ui.TextField(c, value, label, placeholder).Secure()
		if box.Changed() && account != "" {
			if m.pendingSecrets == nil {
				m.pendingSecrets = map[string]string{}
			}
			m.pendingSecrets[account] = *value
			m.pendingApply = true
		}
		if box.Submitted() {
			m.apply()
		}
	})
}

// numberSetting is one labelled integer field. The field keeps its own draft
// so a half-typed number is not yanked back mid-word, and says what is wrong
// when the draft is not a number in range instead of silently keeping the old
// value.
func (m *SettingsModel) numberSetting(c ui.C, value *int, label string, lo, hi int, hint string) {
	if m.numDrafts == nil {
		m.numDrafts = map[string]string{}
	}
	if m.numberErrors == nil {
		m.numberErrors = map[string]string{}
	}
	draft, ok := m.numDrafts[label]
	if !ok {
		draft = itoaP3(*value)
		m.numDrafts[label] = draft
	}
	fieldRow(c, label, hint, func() {
		box := ui.TextField(c, &draft, label, "")
		m.numDrafts[label] = draft
		n, err := atoiUI(draft)
		switch {
		case err != nil:
			m.numberErrors[label] = strings.ReplaceAll(strings.ReplaceAll(i18nT("setting_number_invalid"), "{lo}", itoa(lo)), "{hi}", itoa(hi))
		case n < lo || n > hi:
			clamped := min(max(n, lo), hi)
			m.numberErrors[label] = strings.ReplaceAll(i18nT("setting_number_clamped"), "{n}", itoa(clamped))
			if clamped != *value {
				*value = clamped
				m.saveOnly()
				m.pendingApply = true
			}
		default:
			delete(m.numberErrors, label)
			if n != *value {
				*value = n
				m.saveOnly()
				m.pendingApply = true
			}
		}
		if msg := m.numberErrors[label]; msg != "" {
			ui.Text(c, msg).Muted().FontSize(11)
		}
		if box.Submitted() {
			m.apply()
		}
	})
}

// contentPrefsRow is the 同步内容 type filter: three switches. Each
// flip is tracked through the declared-snapshot pattern so the
// change persists and the engine rebuilds with the new prefs (the
// review's important #8: the widening re-pull never fired because
// these switches wrote the binding with no changed flag).
func (m *SettingsModel) contentPrefsRow(c ui.C, enabled bool) bool {
	ui.Text(c, i18nT("cloud_sync_content_scope")).Muted()
	p := &m.Store.CloudSyncContent
	changed := false
	ui.Grid(c, 180).Gap(8).Children(func() {
		for _, item := range []struct {
			name  string
			value *bool
			label string
			hint  string
		}{
			{"syncText", &p.Text, i18nT("sync_content_text"), i18nT("sync_content_text_hint")},
			{"syncImage", &p.Image, i18nT("sync_content_image"), i18nT("sync_content_image_hint")},
			{"syncFile", &p.FilePath, i18nT("sync_content_file"), i18nT("sync_content_file_hint")},
		} {
			if m.toggle(item.name, item.value, nil) {
				changed = true
			}
			sw := switchRow(c, item.value, item.label, item.hint)
			if !enabled {
				sw.Disabled(true)
			}
		}
	})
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

// e2eKeyRow is the key panel: the masked input, the fingerprint of the current
// key (the key itself lives in the OS secret store) and the two actions.
func (m *SettingsModel) e2eKeyRow(c ui.C) {
	fieldRow(c, i18nT("e2e_key"), "", func() {
		draft := m.e2eDraft
		box := ui.TextField(c, &draft, i18nT("e2e_key"), i18nT("e2e_key_placeholder")).Secure()
		m.e2eDraft = draft
		fingerprint := m.Store.E2EFingerprint
		if fingerprint == "" {
			fingerprint = i18nT("e2e_fingerprint_none")
		}
		ui.Text(c, i18nT("e2e_fingerprint")+": "+fingerprint).Muted().FontSize(12)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, i18nT("e2e_generate")).Outline().Clicked() {
				m.generateE2EKey()
			}
			if ui.Button(c, i18nT("e2e_apply")).Clicked() || box.Submitted() {
				m.requestE2E(draft)
			}
		})
		if m.e2eError != "" {
			ui.Text(c, m.e2eError).Muted().FontSize(11)
		}
	})
}

// requestE2E applies draft, asking first when it would replace a key other
// devices already hold.
func (m *SettingsModel) requestE2E(draft string) {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		m.e2eError = i18nT("e2e_key_required")
		return
	}
	if m.Store.E2EFingerprint != "" {
		m.pendingE2E = draft
		m.confirmE2E = true
		return
	}
	m.applyE2E(draft)
}

// applyE2E stores the key and rebuilds the engine with it, or names what was
// wrong with it next to the field.
func (m *SettingsModel) applyE2E(draft string) {
	if m.applyE2EKey(draft) {
		// The key changed: persist so onSettingsSaved rebuilds the engine with
		// it (the fingerprint alone would lie).
		m.persist()
		m.e2eError = ""
		return
	}
	// An invalid key used to do nothing at all — the user could not tell a
	// format error from a missed click. Say so next to the field.
	m.e2eError = i18nT("e2e_invalid")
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
		return i18nT("sync_status_error")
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
