package uiapp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/vivaui/viva/app"

	"xclip/internal/clipops"
	"xclip/internal/e2e"
	"xclip/internal/i18n"
	"xclip/internal/mqttsvc"
	"xclip/internal/syncsvc"
)

// networkSignature hashes every setting and secret the network stack reads, so
// a settings save that changes none of them (a theme, a sound or a hotkey
// toggle) does not tear down a running sync cycle and the MQTT session only to
// rebuild them identically.
func (a *App) networkSignature(secrets Secrets) string {
	if a.settings == nil {
		return ""
	}
	parts := []string{
		boolText(a.settings.CloudSyncEnabled),
		a.settings.CloudSyncURL,
		a.settings.CloudSyncUser,
		a.settings.CloudSyncBasePath,
		itoa(a.settings.CloudSyncIntervalSec),
		boolText(a.settings.MqttEnabled),
		a.settings.MqttServer,
		itoa(a.settings.MqttPort),
		a.settings.MqttUser,
		a.settings.MqttTopic,
		secrets.WebDAVPassword,
		secrets.MqttPassword,
		secrets.E2EKey,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// wireNetwork builds (or rebuilds) the sync engine and the MQTT client from
// the current settings and secrets, wires the notice protocol and the
// clipboard ingest, and starts both. Called at boot and after every settings
// save (the restart semantics of upstream's restart_cloud_sync_client /
// restart_mqtt_client).
func (a *App) wireNetwork() {
	if a.Store == nil || a.settings == nil {
		return
	}
	secrets := LoadSecrets()
	a.networkSig = a.networkSignature(secrets)
	// The engine being replaced may be mid-cycle with a sleep-prevention hold
	// that its (now ignored) status callback can no longer release.
	a.releaseSyncAwake()
	// ---- WebDAV sync engine ----
	if a.Sync != nil {
		a.Sync.Stop()
		a.Sync = nil
	}
	if a.settings.CloudSyncEnabled && a.settings.CloudSyncURL != "" {
		var keys *e2e.Keys
		if secrets.E2EKey != "" {
			if parsed, ok := e2e.Parse(secrets.E2EKey); ok {
				keys = parsed
			} else {
				// A corrupted secret used to downgrade the device to plaintext in
				// silence: every peer then skipped it as keyless and nothing said
				// why. Name it in the log (the settings page shows the fingerprint).
				log.Printf("xclip: e2e key unparseable; syncing in plaintext")
			}
		}
		deviceID := a.deviceID()
		// Declare before the Config literal: the OnStatus closure below compares
		// a.Sync against this variable, and a := ... would not have it in scope
		// inside its own initialiser.
		var engine *syncsvc.Engine
		engine = syncsvc.NewEngine(syncsvc.Config{
			DeviceID: deviceID, Enabled: true,
			URL: a.settings.CloudSyncURL, User: a.settings.CloudSyncUser,
			Password: secrets.WebDAVPassword, BasePath: a.settings.CloudSyncBasePath,
			E2E: keys, Store: a.Store, DataDir: a.DataDir, Secrets: a.Store,
			Notifier: func() { a.publishNotice(deviceID) },
			// A peer pushed settings: the engine wrote them straight to the
			// store, and nothing else tells the running app that its hotkeys,
			// theme, language and pipeline are stale.
			OnSettingsApplied: a.settingsApplied,
			// The tray tooltip follows the sync state (the review's
			// minor #11: it was computed once at tray creation).
			OnStatus: func(st syncsvc.Status) {
				a.refreshTrayTooltip()
				// The settings window shows the counters and the state: a status
				// change has to repaint it, or they freeze at the values they had
				// when the window opened.
				a.postInvalidate()
				// Keep the machine awake while a cycle runs (P5): the hold is
				// reference-counted, so entering "syncing" twice or overlapping
				// with another holder shares one PreventSleep call. A status from a
				// SUPERSEDED engine is ignored: wireNetwork can rebuild the engine
				// while an old cycle is in flight, and its late callback would
				// release an awakeSync hold the new engine never took.
				if a.Sync != engine {
					return
				}
				if st.State == "syncing" {
					a.holdSyncAwake()
				} else {
					a.releaseSyncAwake()
				}
			},
		})
		a.Sync = engine
		engine.Start(a.settings.CloudSyncIntervalSec)
	}
	// ---- MQTT client + handler ----
	if a.MQTT != nil {
		a.MQTT.Stop()
		a.MQTT.Close()
		a.MQTT = nil
		a.mqttH = nil
	}
	if a.settings.MqttEnabled && a.settings.MqttServer != "" {
		client, err := mqttsvc.New(mqttsvc.Config{
			Host: a.settings.MqttServer, Port: a.settings.MqttPort,
			User: a.settings.MqttUser, Pass: secrets.MqttPassword,
			ClientID: a.mqttClientID(), Topic: a.settings.MqttTopic,
			// TLS is inferred from the port (8883/443) because the settings page
			// has no protocol switch: TieZ carries an explicit mqtt protocol
			// selection plus a legacy mqtt_ssl flag, so a TLS broker on a non-standard
			// port (or plaintext on 8883) is not configurable here. Recorded as a
			// known gap rather than invented settings for it.
			SSL: a.settings.MqttPort == 8883 || a.settings.MqttPort == 443,
		})
		if err == nil {
			handler := mqttsvc.NewHandler(mqttsvc.HandlerConfig{
				OwnDevice: a.deviceID(),
				OwnTopic:  a.settings.MqttTopic,
				Ingest:    a.ingestMQTT,
				PersistDigest: func(digest string) {
					_ = a.Store.SettingSet("mqtt_last_retained_sha256", digest)
				},
				NoticeSink: func() {
					if a.Sync != nil {
						a.Sync.RequestSync()
					}
				},
				OpenMqtt: openMQTTFor(secrets.E2EKey),
			})
			handler.SetScope(a.syncScope())
			handler.SetOwnTopic(a.settings.MqttTopic)
			client.OnMessage(handler.Message)
			// Every connection (the first and every reconnect) carries the
			// subscription: a broker kick or a dropped session loses it,
			// and Run's reconnect must restore it.
			client.OnConnect(func() {
				// Log a failed subscription instead of swallowing it: a refused or
				// timed-out SUBACK leaves the connection "connected" but listening
				// to nothing, and the silence was invisible until a message simply
				// never arrived (TieZ reconnects 2s after a failed subscribe; the
				// log at least names the topic that did not take).
				if err := client.Subscribe(a.settings.MqttTopic); err != nil {
					log.Printf("xclip: mqtt subscribe %s: %v", a.settings.MqttTopic, err)
				}
				// The sync-notice topic lives under a different MQTT root
				// ("xclip-sync/v1/<hash>/changed"), so the clipboard topic's
				// subscription does not cover it: without this the inbound
				// webdav_changed notices never arrive and the realtime half of
				// sync is dead (TieZ subscribes both).
				if err := client.Subscribe(mqttsvc.NotificationTopic(a.settings.MqttTopic)); err != nil {
					log.Printf("xclip: mqtt subscribe notice: %v", err)
				}
			})
			// The retained digest survives restarts (XClip's
			// mqtt_last_retained_sha256).
			if v, ok2, err := a.Store.SettingGet("mqtt_last_retained_sha256"); err == nil && ok2 {
				handler.SetRetainedDigest(v)
			}
			go client.Run()
			a.MQTT = client
			a.mqttH = handler
		}
	}
	a.startRecoveryLoop()
}

// openMQTTFor adapts the E2E key to the handler's open function; a keyless
// device accepts plaintext only.
func openMQTTFor(key string) func(string, int64) (string, mqttsvc.Rejector) {
	if key == "" {
		return nil
	}
	keys, ok := e2e.Parse(key)
	if !ok {
		return nil
	}
	return func(payload string, nowMS int64) (string, mqttsvc.Rejector) {
		text, rej := keys.OpenMqttText(payload, nowMS)
		return text, mqttsvc.Rejector(rej)
	}
}

// ingestMQTT lands a broker clipboard message: through the capture pipeline
// (so dedup and the privacy rules apply) with source_app "mqtt", marked as
// the app's own write so the watcher does not capture the echo. With the
// notification switch on, a system notification announces it (the hint's
// promise: "新消息提醒，不自动打开主窗口"), and the same text twice in a
// row notifies once (XClip's LAST_NOTIFIED).
func (a *App) ingestMQTT(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	_ = a.ownWrite(func() error { return app.SetClipboardText(text) })
	if a.Pipeline == nil {
		return
	}
	entry, _, err := a.Pipeline.Capture(clipops.CaptureInput{
		Kind: clipops.CaptureText, Text: text, SourceApp: "mqtt",
		Timestamp: time.Now().UnixMilli(),
	})
	if err != nil {
		return
	}
	if a.main != nil && entry.ID != 0 {
		a.onCaptured(entry, false)
	}
	if a.settings != nil && a.settings.MqttNotification {
		a.notifyIncoming(text)
	}
}

// notifyIncoming is the MQTT message notification with same-text dedup.
func (a *App) notifyIncoming(text string) {
	folded := strings.Join(strings.Fields(text), " ")
	// Truncate on a rune boundary: cutting the byte slice at 120 can land in the
	// middle of a multi-byte character and leave a broken glyph at the notice's
	// end.
	if runes := []rune(folded); len(runes) > 120 {
		folded = string(runes[:120]) + "…"
	}
	// XClip's LAST_NOTIFIED: the same text within 10 seconds notifies
	// once; after that it notifies again (a genuine repeat).
	if folded == a.lastNotified && time.Since(a.lastNotifiedAt) < 10*time.Second {
		return
	}
	a.lastNotified = folded
	a.lastNotifiedAt = time.Now()
	if a.main != nil && a.main.Notify != nil {
		a.main.Notify(i18n.T("app_name"), folded)
		return
	}
	a.notify(i18n.T("app_name"), folded)
}

// publishNotice announces a committed WebDAV state (best effort: a failed
// publish never turns a successful sync into an error).
func (a *App) publishNotice(deviceID string) {
	if a.MQTT == nil || a.settings == nil {
		return
	}
	// A notice carries the scope and the receiving side compares it, so a device
	// without a WebDAV location publishes nothing: every peer would refuse the
	// notice for want of a scope to match, and the silence read as a dead broker.
	scope, ok := a.syncScopeOK()
	if !ok {
		return
	}
	payload, err := mqttsvc.EncodeNotice(scope, deviceID)
	if err != nil {
		return
	}
	topic := mqttsvc.NotificationTopic(a.settings.MqttTopic)
	_ = a.MQTT.Publish(topic, payload, 1, false)
}

// syncScope is the digest of the device's WebDAV location, which is what a
// sync notice matches: every peer that syncs to the same place carries the
// same scope, and one that has no WebDAV URL has none to carry.
func (a *App) syncScope() string {
	scope, _ := a.syncScopeOK()
	return scope
}

// syncScopeOK reports whether the device has a WebDAV location to sync to.
func (a *App) syncScopeOK() (string, bool) {
	if a.settings == nil {
		return "", false
	}
	return mqttsvc.WebDAVScope(a.settings.CloudSyncURL, a.settings.CloudSyncUser, a.settings.CloudSyncBasePath)
}

// deviceID is the anonymous per-install id (XClip's app.anon_id): derived
// from the machine id so a reinstall with a wiped data directory keeps the
// same identity (the server does not see a new device), stored and never
// synced. Upstream corrects drift the same way (build_anon_id(machine_id)).
func (a *App) deviceID() string {
	if v, ok, err := a.Store.SettingGet("app.anon_id"); err == nil && ok && v != "" {
		return v
	}
	id := newDeviceID()
	_ = a.Store.SettingSet("app.anon_id", id)
	return id
}

// mqttClientID is the broker session id: derived from the device id so two
// machines sharing a topic never collide (XClip's default_client_id).
func (a *App) mqttClientID() string {
	return "xclip_" + shortHash(a.deviceID())
}

func shortHash(s string) string {
	h := uint64(1469598103934665603)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return fmt.Sprintf("%016x", h)
}

func newDeviceID() string {
	// The machine id: the Windows MachineGuid registry value, or the host's
	// machine name where the registry is unreachable (tests, other OS).
	if id := machineID(); id != "" {
		return "dev-" + shortHash(id)
	}
	return fmt.Sprintf("dev-%x", shortHash(fmt.Sprintf("%d", time.Now().UnixMilli())))
}

// trayTooltip is the tray's status line: the app name plus the sync state
// (last sync time, last error, up/received counts) when a sync exists.
func (a *App) trayTooltip() string {
	base := i18n.T("tray_tooltip")
	if a.Sync == nil {
		return base
	}
	st := a.Sync.Status()
	switch st.State {
	case "disabled":
		return base
	case "syncing":
		return base + " · " + i18n.T("sync_status_syncing")
	case "error":
		return base + " · " + i18n.T("sync_status_error") + ": " + st.LastError
	case "idle":
		line := base + " · " + i18n.T("sync_status_idle")
		if st.LastSyncAt > 0 {
			line += " · " + i18n.T("sync_status_last") + ": " + formatTimeMS(st.LastSyncAt)
		}
		line += fmt.Sprintf(" · ↑%d ↓%d", st.Uploaded, st.Received)
		return line
	}
	return base
}

// syncNow runs one sync cycle on demand (the tray's 立即同步). It goes
// through the engine's wake channel: the loop is single-flight, so a cycle
// already running merges this request instead of racing it.
func (a *App) syncNow() {
	if a.Sync == nil {
		return
	}
	a.Sync.RequestSync()
}

// SyncStatus exposes the engine's status to the settings page.
func (a *App) SyncStatus() syncsvc.Status {
	if a.Sync == nil {
		return syncsvc.Disabled()
	}
	return a.Sync.Status()
}

func formatTimeMS(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("15:04:05")
}

// generateE2EKey mints a new key into the settings page's draft and applies
// it on the next confirm (the panel's flow: type or generate → confirm →
// fingerprint shows).
func (m *SettingsModel) generateE2EKey() {
	m.e2eDraft = e2e.Generate()
}

// applyE2EKey stores the key (secret) and records its fingerprint; it
// reports whether the key took (the caller persists so the engine rebuilds).
func (m *SettingsModel) applyE2EKey(key string) bool {
	keys, ok := e2e.Parse(key)
	if !ok {
		return false
	}
	sec := LoadSecrets()
	sec.E2EKey = key
	sec.SaveSecrets()
	// The share code reads the model's copy, so it has to follow the store.
	m.e2eKey = key
	m.Store.E2EFingerprint = keys.Fingerprint()
	_ = m.backend.SettingSet(keyE2EFingerprint, m.Store.E2EFingerprint)
	m.e2eDraft = ""
	return true
}

// App.SyncStatus adapts the engine's status for the settings page.
func (a *App) syncStatusView() syncStatusView {
	if a.Sync == nil {
		return syncStatusView{State: "disabled"}
	}
	st := a.Sync.Status()
	return syncStatusView{
		State: st.State, LastSyncAt: st.LastSyncAt, LastError: st.LastError,
		Uploaded: st.Uploaded, Received: st.Received, Skipped: st.Skipped,
	}
}

// machineID is the stable per-machine identifier (XClip's get_machine_id):
// the Windows MachineGuid when available, else the hostname.
func machineID() string {
	if v, ok, err := machineGUID(); err == nil && ok && v != "" {
		return v
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}
	return ""
}

// refreshTrayTooltip re-renders the status item's tooltip (viva requires the
// event-loop thread; Post routes through the invalidator's queue when the
// host has one, and applies inline on the test host).
func (a *App) refreshTrayTooltip() {
	apply := func() {
		if a.status != nil {
			a.status.SetTooltip(a.trayTooltip())
		}
	}
	if a.invalid != nil {
		if !a.invalid.Post(apply) {
			apply()
		}
		return
	}
	apply()
}

// postInvalidate repaints from another goroutine (the sync engine's status
// callback runs on the engine's worker).
func (a *App) postInvalidate() {
	if a.invalid != nil {
		a.invalid.Post(func() { a.invalidate() })
		return
	}
	a.invalidate()
}

// settingsApplied reloads what a peer's settings pull wrote: the engine calls
// it from its own goroutine, so the reload hops to the window thread.
func (a *App) settingsApplied() {
	apply := func() { a.onSettingsSaved() }
	if a.invalid != nil {
		if !a.invalid.Post(apply) {
			apply()
		}
		return
	}
	apply()
}
