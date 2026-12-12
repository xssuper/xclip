package syncsvc

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"xclip/internal/e2e"
	"xclip/internal/store"
	"xclip/internal/webdav"
)

// SettingsKey is the subset of uiapp.Settings the engine reads (the engine
// does not import the UI).
type SettingsKey interface {
	SettingGet(key string) (string, bool, error)
	SettingSet(key, value string) error
}

// Config is everything one Engine needs (XClip's CloudSyncConfig).
type Config struct {
	DeviceID string
	Enabled  bool
	URL      string
	User     string
	Password string
	BasePath string
	E2E      *e2e.Keys
	Store    *store.Store
	DataDir  string      // image blobs hydrate into <DataDir>/attachments
	Secrets  SettingsKey // settings table (cloud_sync_* state keys)
	Notifier func()      // announce after a successful head upload (MQTT)
	NowFunc  func() int64
	// OnStatus fires after every status change (the tray tooltip
	// refresh, the review's minor #11).
	OnStatus func(Status)
	// OnSettingsApplied fires after a pull wrote at least one peer setting
	// into the settings table, so the running app can reload them (hotkeys,
	// theme, capture pipeline, language) instead of keeping its stale
	// in-memory struct — which the next local save would then write back
	// over the peer's values. It is called on the ENGINE's goroutine, never
	// on the caller's thread: the callback must hop to its own thread (an
	// invalidator Post) before touching UI state.
	OnSettingsApplied func()
}

// Engine runs the sync cycles against one WebDAV target.
type Engine struct {
	cfg    Config
	client *webdav.Client
	mu     sync.Mutex
	wake   chan struct{}
	stop   chan struct{}
	status Status
	// running is the single-flight gate: one cycle at a time; a request
	// that arrives during a cycle sets pending, and the cycle runs it once
	// more before returning (the wake channel merges the queue side).
	running   bool
	pending   bool
	blobCache map[string]int64 // relative blob path → uploaded-at ms
	// tombIndex caches (content_type, content_hash) → deleted_at for ONE
	// applyRemoteChanges cycle: the content half asks it whether a remote item
	// was deleted locally after it was copied. Built once per cycle.
	tombIndex map[tombKey]int64
	// blobCacheDirty marks uploads that are not persisted yet; the map is
	// written once per cycle (see flushBlobCache), not once per blob.
	blobCacheDirty bool
}

// trimBlobCache keeps the newest blobCacheCap entries by uploaded-at.
func trimBlobCache(cache map[string]int64) map[string]int64 {
	if len(cache) <= blobCacheCap {
		return cache
	}
	type kv struct {
		path string
		ts   int64
	}
	all := make([]kv, 0, len(cache))
	for k, v := range cache {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ts > all[j].ts })
	trimmed := make(map[string]int64, blobCacheCap)
	for _, pair := range all[:blobCacheCap] {
		trimmed[pair.path] = pair.ts
	}
	return trimmed
}

// tombKey identifies a tombstone the way the sync dedup does.
type tombKey struct {
	contentType string
	hash        int64
}

// NewEngine builds the engine; a disabled or unconfigured engine still
// constructs (SyncOnce reports disabled).
func NewEngine(cfg Config) *Engine {
	if cfg.NowFunc == nil {
		cfg.NowFunc = func() int64 { return time.Now().UnixMilli() }
	}
	e := &Engine{
		cfg:       cfg,
		wake:      make(chan struct{}, 1),
		stop:      make(chan struct{}, 1),
		blobCache: map[string]int64{},
	}
	if cfg.URL != "" {
		e.client = webdav.NewClient(cfg.URL, cfg.User, cfg.Password, cfg.BasePath)
		// The blob cache survives restarts (TieZ persists it, capped at 5000):
		// an in-memory-only cache forgets every upload on each settings save,
		// so the next snapshot re-PUTs every blob, and a server-side blob loss
		// is never noticed because the cache still says "uploaded". Loaded here
		// and trimmed to the cap; cleared when the e2e key changes or the head
		// goes missing (see e2eChanged / resolveHead).
		e.blobCache = trimBlobCache(e.jsonMap(blobCacheSettingKey))
	}
	return e
}

// blobCacheSettingKey persists the blob cache; blobCacheCap bounds it (TieZ's
// 5000-entry limit) so a large history does not grow the settings row forever.
const (
	blobCacheSettingKey = "cloud_sync_webdav_blob_cache"
	blobCacheCap        = 5000
)

// Status reports the last cycle's outcome.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

func (e *Engine) setStatus(s Status) {
	e.mu.Lock()
	e.status = s
	onStatus := e.cfg.OnStatus
	e.mu.Unlock()
	if onStatus != nil {
		onStatus(s)
	}
}

// RequestSync wakes the loop for one immediate cycle (the notification
// path): a cycle already running merges this request into one more cycle
// after it, instead of racing it.
func (e *Engine) RequestSync() {
	select {
	case e.wake <- struct{}{}:
	default: // one pending wake is enough
	}
}

// Start runs the cycle loop until Stop or the process ends.
func (e *Engine) Start(intervalSecs int) {
	if intervalSecs <= 0 {
		intervalSecs = 120
	}
	go func() {
		ticker := time.NewTicker(time.Duration(intervalSecs) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-e.stop:
				return
			case <-e.wake:
				e.SyncOnce(false)
			case <-ticker.C:
				e.SyncOnce(false)
			}
		}
	}()
}

// Stop ends the loop and abandons a cycle still in flight. The client is
// closed too: a cycle parked in the WebDAV rate-limit cooldown (or waiting on a
// dead host) otherwise kept running — and kept writing to the old server — for
// minutes after a settings save had replaced the engine.
func (e *Engine) Stop() {
	select {
	case e.stop <- struct{}{}:
	default:
	}
	if e.client != nil {
		e.client.Close()
	}
}

// SyncOnce is one cycle (XClip's sync_once_webdav), in order:
// ensure collections → resolve head → align local seq → pull snapshots →
// pull settings → pull ops → push deltas (+tombstones) as ops batches →
// maybe push snapshot + settings → upload head → notify.
func (e *Engine) SyncOnce(force bool) (Status, error) {
	if e.cfg.Store == nil || !e.cfg.Enabled || e.client == nil {
		e.setStatus(Disabled())
		return Disabled(), nil
	}
	// Single flight: a cycle already running takes this call's place as the
	// pending one and returns the running cycle's status when it is done
	// (the loop's next wake runs the pending cycle).
	e.mu.Lock()
	if e.running {
		e.pending = true
		e.mu.Unlock()
		return e.Status(), nil
	}
	e.running = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.running = false
		again := e.pending
		e.pending = false
		e.mu.Unlock()
		if again {
			e.RequestSync()
		}
	}()
	e.setStatus(Status{State: "syncing", Running: true})
	now := e.cfg.NowFunc()
	st, err := e.syncOnce(force, now)
	if err != nil {
		// Carry the previous cycle's counts and success time into the error
		// status: replacing it wholesale left the settings page showing only
		// LastError, with "last synced" and the ↑↓ counters blanked whenever a
		// cycle failed. Running stays false — nothing is actually in flight.
		e.mu.Lock()
		bad := e.status
		e.mu.Unlock()
		bad.State = "error"
		bad.Running = false
		bad.LastError = fmt.Sprintf("webdav: %v", err)
		e.setStatus(bad)
		return bad, err
	}
	st.LastSyncAt = now
	e.setStatus(st)
	_ = e.setSetting("cloud_sync_cursor", fmt.Sprintf("%d", now))
	return st, nil
}

func (e *Engine) syncOnce(force bool, now int64) (Status, error) {
	st := Status{State: "idle", Running: true}
	s := e.cfg.Store
	// Uploads that happened before a mid-cycle failure still happened: persist
	// them on every exit path, trimmed to the cap.
	defer e.flushBlobCache()
	paths := struct{ head, devices, settings, ops, blobs string }{
		head: webdav.HeadPath, devices: webdav.DevicesPath, settings: webdav.SettingsPath,
		ops: webdav.OpsPath, blobs: webdav.BlobsPath,
	}
	// 0. Collections.
	if err := e.client.EnsureCollections(paths.devices, paths.settings, paths.ops, paths.blobs); err != nil {
		return st, err
	}
	// 1. Head. A missing or corrupt head rebuilds from the server's files.
	head, err := e.resolveHead(paths, now)
	if err != nil {
		return st, err
	}
	// 2. Local seq alignment: a reinstall on the same device id restarts at
	//    0 while the head remembers more; peers past those numbers would skip
	//    new ops, so move up.
	localSeq := e.getInt("cloud_sync_webdav_local_seq")
	recovered := opSeqAfterHead(localSeq, head, e.cfg.DeviceID)
	if recovered != localSeq {
		_ = e.setSetting("cloud_sync_webdav_local_seq", fmt.Sprintf("%d", recovered))
		localSeq = recovered
	}
	// 3. Pull: snapshots, settings, ops.
	prefs := e.contentPrefs()
	received, err := e.pullSnapshots(head, prefs, now, &st)
	if err != nil {
		return st, err
	}
	settingsReceived, err := e.pullSettings(head, &st)
	if err != nil {
		return st, err
	}
	received += settingsReceived
	opsReceived, err := e.pullOps(head, prefs, &st)
	if err != nil {
		return st, err
	}
	received += opsReceived
	st.Received = received
	// The pull phase is done: only now are these the prefs a pull applied.
	e.recordPrefs(prefs)
	// 4. Push: local entries + tombstones as ops batches.
	cursor := e.getInt("cloud_sync_cursor")
	candidates, err := e.fetchSyncable(cursor)
	if err != nil {
		return st, err
	}
	items := EntriesToItems(candidates, prefs)
	tombstones, err := s.TombstonesSince(cursor)
	if err != nil {
		return st, err
	}
	items = append(items, TombstoneItems(tombstones)...)
	index, err := s.LocalSyncIndex()
	if err != nil {
		return st, err
	}
	deltas, _ := CollectLocalIncremental(items, index)
	// Push the deltas' blobs BEFORE chunking them into ops (TieZ runs
	// process_items_blobs_before_push here): without it an image delta goes
	// out carrying the SENDER's local path and a long text delta goes out
	// fully inlined, so the peer's Insert leaves an image pointing at a file
	// that does not exist there — and when the snapshot's blob version later
	// arrives, the differing content inserts a SECOND entry. The broken-path entry
	// then lives forever. pushBlobs rewrites the items in place to blob refs
	// and reports the keys it could not upload; those fall through to the
	// snapshot path (and the index exclusion) as before.
	if len(deltas) > 0 {
		blobSkipped, err := e.pushBlobs(&deltas)
		if err != nil {
			return st, err
		}
		for k := range blobSkipped {
			delete(index, k)
		}
	}
	headDirty := false
	uploaded := 0
	if len(deltas) > 0 {
		skipped, err := e.pushOpsBatches(deltas, localSeq, &head, &headDirty)
		if err != nil {
			return st, err
		}
		localSeq += int64(len(deltas)+OpBatchSize-1) / OpBatchSize
		_ = e.setSetting("cloud_sync_webdav_local_seq", fmt.Sprintf("%d", localSeq))
		pushed := WithoutSyncKeys(deltas, skipped)
		// Record the pushed digests in the index (merge, not replace: the
		// snapshot path replaces it wholesale later).
		merged := map[string]string{}
		for k, v := range index {
			merged[k] = v
		}
		for _, item := range pushed {
			if key := SyncKeyFor(item); key != "" {
				merged[key] = SyncDigestFor(item)
			}
		}
		if err := s.ReplaceLocalSyncIndex(merged); err != nil {
			return st, err
		}
		uploaded += len(pushed)
		if d := headDevice(head, e.cfg.DeviceID); d != nil {
			if localSeq > d.LatestOpSeq {
				d.LatestOpSeq = localSeq
			}
		}
		headDirty = true
		st.Skipped += len(skipped)
	}
	// 5. Snapshot (periodic, forced, or when the E2E key changed).
	shouldSnap := force || e.e2eChanged() || ShouldPushSnapshot(e.getInt("cloud_sync_webdav_last_snapshot_push_at"), now, e.snapshotIntervalSecs(), len(deltas) > 0)
	if shouldSnap {
		localItems, err := e.fetchAll()
		if err != nil {
			return st, err
		}
		snapshotItems := EntriesToItems(localItems, prefs)
		skipped, err := e.pushBlobs(&snapshotItems)
		if err != nil {
			return st, err
		}
		// Every tombstone still on record travels with the snapshot: the ops
		// batches this cycle wrote are deleted below, and a peer that has not
		// pulled them skips straight to the snapshot — a deletion with no
		// carrier there is a deletion that never arrives.
		allTombstones, err := s.TombstonesSince(0)
		if err != nil {
			return st, err
		}
		snap := DeviceSnapshot{
			DeviceID: e.cfg.DeviceID, UpdatedAt: now,
			LatestOpSeq: localSeq, Entries: snapshotItems,
			Tombstones: TombstoneItems(allTombstones),
		}
		body, err := json.Marshal(snap)
		if err != nil {
			return st, err
		}
		if err := e.putJSON(webdav.DevicePath(e.cfg.DeviceID), body, e2e.KindSnapshot); err != nil {
			return st, err
		}
		uploaded += len(snapshotItems)
		// The snapshot carries the full state — deletions included — so
		// tombstones at or before it are history: purge them (TieZ does)
		// instead of letting the table grow.
		if _, perr := e.cfg.Store.PurgeTombstones(now); perr != nil {
			log.Printf("xclip: tombstone purge: %v", perr)
		}
		d := headDevice(head, e.cfg.DeviceID)
		if d != nil {
			if localSeq > d.LatestOpSeq {
				d.LatestOpSeq = localSeq
			}
			if now > d.SnapshotUpdatedAt {
				d.SnapshotUpdatedAt = now
			}
			if localSeq > d.SnapshotOpSeq {
				d.SnapshotOpSeq = localSeq
			}
		}
		// Settings travel with the snapshot (XClip uploads them right after).
		sentSettings, err := e.pushSettingsSnapshot(now)
		if err != nil {
			return st, err
		}
		uploaded += sentSettings
		if d := headDevice(head, e.cfg.DeviceID); d != nil {
			if now > d.SettingsUpdatedAt {
				d.SettingsUpdatedAt = now
			}
		}
		headDirty = true
		_ = e.setSetting("cloud_sync_webdav_last_snapshot_push_at", fmt.Sprintf("%d", now))
		_ = e.setSetting("cloud_sync_e2e_fingerprint", e.fingerprint())
		// The snapshot carries everything: the index becomes exactly it.
		final := WithoutSyncKeys(snapshotItems, skipped)
		collapse := CollapseBySyncKey(final)
		newIndex := map[string]string{}
		for k, item := range collapse {
			newIndex[k] = SyncDigestFor(item)
		}
		if err := s.ReplaceLocalSyncIndex(newIndex); err != nil {
			return st, err
		}
		headDirty = true
		st.Skipped += len(skipped)
		// XClip's cleanup_local_webdav_ops: the snapshot carries
		// everything up to the head seq, so the device's older op
		// batches are dead weight (a peer that already pulled them
		// keeps its cursor; one that did not, pulls the snapshot).
		if d := headDevice(head, e.cfg.DeviceID); d != nil {
			e.cleanupLocalOps(paths.ops, d.LatestOpSeq)
		}
	}
	// 6. Head upload + notify. The PUT merges with whatever a peer wrote
	// meanwhile (fetch→merge→verify, up to 3 tries — XClip's
	// upload_webdav_sync_head): two devices writing the head in the same
	// window must not lose each other's device sections.
	if headDirty {
		if err := e.uploadHead(paths.head, head, now); err != nil {
			return st, err
		}
		if e.cfg.Notifier != nil {
			e.cfg.Notifier()
		}
	}
	st.Uploaded = uploaded
	st.State = "idle"
	return st, nil
}

// ---- head ----

func (e *Engine) resolveHead(paths struct{ head, devices, settings, ops, blobs string }, now int64) (*webdav.SyncHead, error) {
	data, found, err := e.client.GetFound(paths.head)
	if err != nil {
		return nil, err
	}
	if found {
		if head, ok := webdav.ParseHead(data); ok {
			if e.headRebuildDue(now) {
				rebuilt := e.rebuildHead()
				head.Merge(rebuilt)
				// Stamp the periodic rebuild too (only the corrupt/missing branch
				// used to): without it every cycle re-scanned devices/ and re-GETs
				// every device snapshot, burning requests for nothing.
				_ = e.setSetting("cloud_sync_webdav_last_head_rebuild_at", fmt.Sprintf("%d", now))
				return head, nil
			}
			return head, nil
		}
	}
	// Missing or corrupt: rebuild from the server's device files. The server's
	// blobs may have gone with them, so the cache's "uploaded" claims cannot be
	// trusted either — drop it and let the next snapshot re-upload.
	e.blobCache = map[string]int64{}
	e.saveJSONMap(blobCacheSettingKey, e.blobCache)
	rebuilt := e.rebuildHead()
	_ = e.setSetting("cloud_sync_webdav_last_head_rebuild_at", fmt.Sprintf("%d", now))
	return rebuilt, nil
}

func (e *Engine) headRebuildDue(now int64) bool {
	last := e.getInt("cloud_sync_webdav_last_head_rebuild_at")
	if last <= 0 {
		return true
	}
	return now-last >= int64(HeadRebuildIntervalSecs)*1000
}

// rebuildHead scans devices/ and builds a head from the snapshots' own
// metadata (XClip's rebuild_webdav_sync_head).
func (e *Engine) rebuildHead() *webdav.SyncHead {
	head := &webdav.SyncHead{Devices: map[string]*webdav.DeviceHead{}}
	names, err := e.client.ListDevices(webdav.DevicesPath)
	if err != nil {
		return head
	}
	for _, name := range names {
		device := strings.TrimSuffix(name, ".json")
		data, ok, err := e.client.GetFound(webdav.DevicePath(device))
		if err != nil || !ok {
			continue
		}
		var snap DeviceSnapshot
		if json.Unmarshal(data, &snap) != nil {
			continue
		}
		head.Devices[device] = &webdav.DeviceHead{
			LatestOpSeq:       snap.LatestOpSeq,
			SnapshotUpdatedAt: snap.UpdatedAt,
			SnapshotOpSeq:     snap.LatestOpSeq,
		}
		// A device's settings head is the SETTINGS file's own UpdatedAt, not the
		// snapshot's: the two diverge when the settings file is touched without a
		// new snapshot (TieZ reads settings/<device>.json's updated_at), and
		// using the snapshot's makes a settings pull fire late or not at all.
		if data, ok, err := e.client.GetFound(webdav.SettingsPathFor(device)); err == nil && ok {
			var setSnap SettingsSnapshot
			if json.Unmarshal(data, &setSnap) == nil && setSnap.UpdatedAt > 0 {
				head.Devices[device].SettingsUpdatedAt = setSnap.UpdatedAt
			}
		}
	}
	return head
}

func (e *Engine) e2eChanged() bool {
	prev := e.getSetting("cloud_sync_e2e_fingerprint")
	cur := e.fingerprint()
	if prev != cur {
		// The blobs on the server were sealed with the previous key: under the
		// new key they are unreadable, so every cached "uploaded" is a lie. Drop
		// the cache (and the stored fingerprint is updated by the caller's
		// snapshot push) so the blobs re-upload under the new key.
		e.blobCache = map[string]int64{}
		e.saveJSONMap(blobCacheSettingKey, e.blobCache)
	}
	return prev != cur
}

func (e *Engine) fingerprint() string {
	if e.cfg.E2E == nil {
		return ""
	}
	return e.cfg.E2E.Fingerprint()
}

// uploadHead writes head.json with a merge-before-PUT retry loop: the fresh
// remote head folds into the local one (max of every field per device), the
// result is re-uploaded, and the loop verifies the upload stuck (the remote
// head covers the local one) up to 3 times.
func (e *Engine) uploadHead(rel string, head *webdav.SyncHead, now int64) error {
	for attempt := 0; attempt < 3; attempt++ {
		head.UpdatedAt = now
		body, err := head.Marshal()
		if err != nil {
			return err
		}
		if err := e.client.Put(rel, body); err != nil {
			return err
		}
		// Verify: re-read and merge-check.
		data, ok, err := e.client.GetFound(rel)
		if err != nil {
			return err
		}
		remote, okParse := webdav.ParseHead(data)
		if !ok || !okParse {
			return nil // unreadable back: accept the write
		}
		probe := &webdav.SyncHead{Devices: map[string]*webdav.DeviceHead{}}
		probe.Merge(head)
		if headCovers(remote, probe) {
			return nil
		}
		// A peer wrote between the PUT and the read: fold it in and retry.
		head.Merge(remote)
	}
	// Three merges lost to peers: report it instead of returning nil, or a head
	// under constant overwrite looks idle while never landing (TieZ returns the
	// error here).
	return fmt.Errorf("webdav: head merge lost %d times", 3)
}

// headCovers reports whether `actual` (what the server holds) carries every
// device field `expected` demands (XClip's webdav_sync_head_covers).
func headCovers(actual, expected *webdav.SyncHead) bool {
	if actual == nil || expected == nil {
		return false
	}
	if actual.UpdatedAt < expected.UpdatedAt {
		return false
	}
	for id, want := range expected.Devices {
		got := actual.Devices[id]
		if got == nil {
			return false
		}
		if got.LatestOpSeq < want.LatestOpSeq ||
			got.SnapshotUpdatedAt < want.SnapshotUpdatedAt ||
			got.SnapshotOpSeq < want.SnapshotOpSeq ||
			got.SettingsUpdatedAt < want.SettingsUpdatedAt {
			return false
		}
	}
	return true
}

func headDevice(head *webdav.SyncHead, id string) *webdav.DeviceHead {
	if head.Devices == nil {
		head.Devices = map[string]*webdav.DeviceHead{}
	}
	d, ok := head.Devices[id]
	if !ok {
		d = &webdav.DeviceHead{}
		head.Devices[id] = d
	}
	return d
}

func opSeqAfterHead(localSeq int64, head *webdav.SyncHead, deviceID string) int64 {
	d := head.Devices[deviceID]
	if d == nil {
		return localSeq
	}
	if d.LatestOpSeq > localSeq {
		localSeq = d.LatestOpSeq
	}
	if d.SnapshotOpSeq > localSeq {
		localSeq = d.SnapshotOpSeq
	}
	return localSeq
}

// ---- settings (state keys) ----

func (e *Engine) getSetting(key string) string {
	v, ok, err := e.cfg.Secrets.SettingGet(key)
	if err != nil || !ok {
		return ""
	}
	return v
}

func (e *Engine) getInt(key string) int64 {
	var n int64
	if _, err := fmt.Sscanf(e.getSetting(key), "%d", &n); err != nil {
		return 0
	}
	return n
}

func (e *Engine) setSetting(key, value string) error {
	return e.cfg.Secrets.SettingSet(key, value)
}

// prefsWidened reports whether a type came back on since the recorded prefs
// (the recorded prefs are the ones the last SUCCESSFUL pull applied).
func (e *Engine) prefsWidened(prefs ContentPrefs) bool {
	return prefs.Widens(e.recordedPrefs())
}

// recordPrefs stores the prefs a pull applied. It runs only after the pull
// phase succeeded: recording up front meant a cycle that failed mid-pull never
// re-pulled the widened types (the record already said they were applied), and
// it rewrote the row on every cycle even when nothing had changed.
func (e *Engine) recordPrefs(prefs ContentPrefs) {
	if prefs == e.recordedPrefs() {
		return
	}
	if data, err := json.Marshal(prefs); err == nil {
		_ = e.setSetting("cloud_sync_content_prefs_applied", string(data))
	}
}

func (e *Engine) recordedPrefs() ContentPrefs {
	out := ContentPrefs{}
	raw := e.getSetting("cloud_sync_content_prefs_applied")
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (e *Engine) contentPrefs() ContentPrefs {
	prefs := ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
	raw := e.getSetting("cloud_sync_content_prefs")
	if raw == "" {
		return prefs
	}
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		return ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
	}
	return prefs
}

func (e *Engine) snapshotIntervalSecs() int {
	mins := e.getInt("cloud_sync_snapshot_interval_min")
	if mins <= 0 {
		mins = 720
	}
	// XClip clamps to [5, 1440] minutes.
	if mins < 5 {
		mins = 5
	}
	if mins > 1440 {
		mins = 1440
	}
	return int(mins) * 60
}

// ---- local reads ----

func (e *Engine) fetchSyncable(since int64) ([]store.Entry, error) {
	if since <= 0 {
		all, _, err := e.cfg.Store.List(store.ListFilter{Limit: 1 << 20})
		return all, err
	}
	// Push the cursor into SQL (ListFilter.Since covers sort_at/created_at) so
	// the incremental pull no longer fetches the WHOLE history — content and
	// HTML columns included — and throws most of it away in Go. The tag-edit
	// half (tags_updated_at) has no single-column equivalent, so it stays a
	// Go-side widening of the SQL window: ask for everything touched since the
	// cursor OR tag-edited since it, by lowering the SQL bound to the older of
	// the two only when a tag edit is recent enough to matter. Simpler and
	// correct: SQL filters on the time window, then the tag check widens it.
	all, _, err := e.cfg.Store.List(store.ListFilter{Limit: 1 << 20, Since: since})
	if err != nil {
		return nil, err
	}
	// The SQL window covers sort_at/created_at; a tag edit that left both alone
	// is caught by a second, narrow query (TagEditsSince) rather than by pulling
	// the whole history a third time.
	seen := map[int64]bool{}
	out := make([]store.Entry, 0, len(all))
	for _, entry := range all {
		seen[entry.ID] = true
		out = append(out, entry)
	}
	if late, err := e.cfg.Store.TagEditsSince(since); err == nil {
		for _, entry := range late {
			if !seen[entry.ID] {
				out = append(out, entry)
			}
		}
	}
	return out, nil
}

func (e *Engine) fetchAll() ([]store.Entry, error) {
	all, _, err := e.cfg.Store.List(store.ListFilter{Limit: 1 << 20})
	return all, err
}

// ---- blobs ----

// pushBlobs uploads every item's image/long-content/long-HTML payloads as
// blobs and empties the inline fields; an item whose blob fails is dropped
// (its sync key joins skipped so the next cycle retries).
func (e *Engine) pushBlobs(items *[]Item) (map[string]bool, error) {
	skipped := map[string]bool{}
	kept := (*items)[:0]
	for _, item := range *items {
		syncKey := SyncKeyFor(item)
		err := e.uploadItemBlobs(&item)
		if err != nil {
			skipped[syncKey] = true
			continue
		}
		kept = append(kept, item)
	}
	*items = kept
	return skipped, nil
}

func (e *Engine) uploadItemBlobs(item *Item) error {
	if item.DeletedAt > 0 {
		return nil
	}
	if item.ContentType == "image" {
		if !strings.HasPrefix(item.Content, "data:image/") {
			data := readFile(item.Content)
			if data == nil {
				return fmt.Errorf("image path unreadable: %s", item.Content)
			}
			item.Content = "data:image/" + imageMime(data) + ";base64," + encodeBase64(data)
		}
		if item.Content != "" {
			name := e.blobName([]byte(item.Content))
			rel := BlobRelPath(webdav.BlobsPath, BlobKindImage, name)
			if err := e.putBlobIfAbsent(rel, name, []byte(item.Content)); err != nil {
				return err
			}
			item.ContentBlobHash = name
			item.Content = ""
		}
		return nil
	}
	if len(item.Content) > BlobThresholdContent {
		name := e.blobName([]byte(item.Content))
		rel := BlobRelPath(webdav.BlobsPath, BlobKindContent, name)
		if err := e.putBlobIfAbsent(rel, name, []byte(item.Content)); err != nil {
			return err
		}
		item.ContentBlobHash = name
		item.Content = ""
	}
	if item.HTMLContent != nil && len(*item.HTMLContent) > BlobThresholdHTML {
		name := e.blobName([]byte(*item.HTMLContent))
		rel := BlobRelPath(webdav.BlobsPath, BlobKindHTML, name)
		if err := e.putBlobIfAbsent(rel, name, []byte(*item.HTMLContent)); err != nil {
			return err
		}
		item.HTMLBlobHash = name
		item.HTMLContent = nil
	}
	return nil
}

// putBlobIfAbsent uploads when this cycle has not already (the blob cache is
// per-cycle: a repeated blob within one sync is not re-sent).
func (e *Engine) putBlobIfAbsent(rel, name string, data []byte) error {
	if _, ok := e.blobCache[rel]; ok {
		return nil
	}
	if err := e.client.PutType(rel, e.seal(e2e.KindBlob, data), "application/octet-stream"); err != nil {
		return err
	}
	e.blobCache[rel] = e.cfg.NowFunc()
	e.blobCacheDirty = true
	return nil
}

// flushBlobCache persists this cycle's uploads once, trimmed to the cap. It
// used to write the WHOLE map to the settings row on every single blob upload
// and only ever trimmed at engine construction, so a long-lived engine grew
// the row without bound.
func (e *Engine) flushBlobCache() {
	if !e.blobCacheDirty {
		return
	}
	e.blobCacheDirty = false
	e.blobCache = trimBlobCache(e.blobCache)
	e.saveJSONMap(blobCacheSettingKey, e.blobCache)
}

func (e *Engine) blobName(data []byte) string {
	if e.cfg.E2E != nil {
		return e.cfg.E2E.BlobName(data)
	}
	return sha256Hex(data)
}

// hydrateItemBlobs downloads an item's blob payloads back into its fields.
func (e *Engine) hydrateItemBlobs(item *Item) error {
	if item.ContentBlobHash != "" {
		kind := BlobKindContent
		if item.ContentType == "image" {
			kind = BlobKindImage
		}
		rel := BlobRelPath(webdav.BlobsPath, kind, item.ContentBlobHash)
		data, ok, err := e.client.GetFound(rel)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("blob missing: %s", rel)
		}
		opened, ok := e.open(e2e.KindBlob, data)
		if !ok {
			return fmt.Errorf("blob unreadable with this key: %s", rel)
		}
		if item.ContentType == "image" {
			// Save as an attachment file and reference the path (XClip's
			// save_image_to_file): the list renders images by path. The blob
			// may hold either raw image bytes or the data URL the upload side
			// built — decoding only the former wrote the base64 TEXT into an
			// img_*.png, so the peer's "picture" was a text file and every
			// image entry rendered blank. Decode the data URL first (TieZ's
			// save_image_to_file does the same).
			blob := opened
			if text, isData := dataURLPayload(blob); isData {
				decoded, derr := decodeBase64Any(text)
				if derr == nil {
					blob = decoded
				}
			}
			path, err := store.WriteAttachment(filepath.Join(e.cfg.DataDir, "attachments"), blob, imageMime(blob))
			if err != nil {
				item.Content = string(opened) // fallback: the data URL itself
			} else {
				item.Content = path
			}
		} else {
			item.Content = string(opened)
		}
	}
	if item.HTMLBlobHash != "" {
		rel := BlobRelPath(webdav.BlobsPath, BlobKindHTML, item.HTMLBlobHash)
		data, ok, err := e.client.GetFound(rel)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("blob missing: %s", rel)
		}
		opened, ok := e.open(e2e.KindBlob, data)
		if !ok {
			return fmt.Errorf("html blob unreadable with this key: %s", rel)
		}
		html := string(opened)
		item.HTMLContent = &html
	}
	return nil
}

// ---- pull ----

func (e *Engine) pullSnapshots(head *webdav.SyncHead, prefs ContentPrefs, now int64, st *Status) (int, error) {
	cursorMap := e.jsonMap("cloud_sync_webdav_snapshot_cursor_map")
	digests := e.jsonStringSetMap("cloud_sync_webdav_snapshot_digests")
	// Types 「同步内容」 widened since the last pull: the peers' existing
	// entries were filtered out then and their cursors say "pulled" — clear
	// the cursors and digests so they re-arrive (XClip's
	// repull_snapshots_if_prefs_widened).
	if e.prefsWidened(prefs) {
		cursorMap = map[string]int64{}
		digests = map[string]map[string]bool{}
	}
	type candidate struct {
		device string
		at     int64
	}
	var candidates []candidate
	seen := map[string]bool{}
	for device, d := range head.Devices {
		if device == e.cfg.DeviceID || d == nil || d.SnapshotUpdatedAt <= 0 {
			continue
		}
		seen[device] = true
		candidates = append(candidates, candidate{device, d.SnapshotUpdatedAt})
	}
	// Also scan devices/ for snapshots the head does not know about.
	names, err := e.client.ListDevices(webdav.DevicesPath)
	if err != nil {
		return 0, err
	}
	for _, name := range names {
		device := strings.TrimSuffix(name, ".json")
		if device == e.cfg.DeviceID || seen[device] {
			continue
		}
		seen[device] = true
		data, ok, err := e.client.GetFound(webdav.DevicePath(device))
		if err != nil || !ok {
			continue
		}
		var snap DeviceSnapshot
		if json.Unmarshal(data, &snap) != nil || snap.UpdatedAt <= 0 {
			continue
		}
		candidates = append(candidates, candidate{device, snap.UpdatedAt})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].at != candidates[j].at {
			return candidates[i].at > candidates[j].at
		}
		return candidates[i].device < candidates[j].device
	})
	var applied int
	var appliedOps [][2]interface{}
	for _, c := range candidates {
		if len(appliedOps) >= RemoteSnapshotLimit {
			break
		}
		lastPulled := cursorMap[c.device]
		data, ok, err := e.client.GetFound(webdav.DevicePath(c.device))
		if err != nil || !ok {
			st.Skipped++
			continue
		}
		var snap DeviceSnapshot
		opened, okOpen := e.open(e2e.KindSnapshot, data)
		if !okOpen {
			st.Skipped++
			continue
		}
		if json.Unmarshal(opened, &snap) != nil {
			st.Skipped++
			continue
		}
		if snap.UpdatedAt <= lastPulled {
			continue
		}
		// Prefilter and digest-dedup against the last pulled snapshot. The
		// digest set must remember EVERY prefiltered entry, not just the ones
		// applied this round: when a later snapshot only bumps timestamps, the
		// previously-deduped entries are absent from `entries`, so a set built
		// from `entries` forgets them and the next pull re-applies and
		// re-hydrates all of them (Received inflates, work multiplies). Collect
		// the full prefiltered set; drop only the hydration failures so they
		// retry on the owner's next snapshot (TieZ collects `current` from the
		// prefiltered list and removes the failed ones).
		var entries []Item
		previous := digests[c.device]
		current := map[string]bool{}
		for _, item := range snap.Entries {
			if hasSensitiveTag(item.Tags) || !prefs.Includes(item.ContentType) {
				continue
			}
			digest := SyncDigestFor(item)
			current[digest] = true
			if previous[digest] {
				continue
			}
			if err := e.hydrateItemBlobs(&item); err != nil {
				delete(current, digest) // retried via the owner's next snapshot
				continue
			}
			entries = append(entries, item)
		}
		digests[c.device] = current
		cursorMap[c.device] = snap.UpdatedAt
		// The snapshot's deletions go through the same apply path as the ops
		// ones (tombstones first, then content): a peer that skipped the ops
		// batches because this snapshot is newer learns about them here.
		items := entries
		if len(snap.Tombstones) > 0 {
			items = make([]Item, 0, len(entries)+len(snap.Tombstones))
			items = append(items, entries...)
			items = append(items, snap.Tombstones...)
		}
		applied += e.applyRemoteChanges(items, prefs)
		if snap.LatestOpSeq > 0 {
			appliedOps = append(appliedOps, [2]interface{}{c.device, snap.LatestOpSeq})
		}
	}
	e.saveJSONMap("cloud_sync_webdav_snapshot_cursor_map", cursorMap)
	e.saveStringSetMap("cloud_sync_webdav_snapshot_digests", digests)
	if len(appliedOps) > 0 {
		opCursors := e.jsonMap("cloud_sync_webdav_op_cursor_map")
		for _, pair := range appliedOps {
			device := pair[0].(string)
			seq := pair[1].(int64)
			if seq > opCursors[device] {
				opCursors[device] = seq
			}
		}
		e.saveJSONMap("cloud_sync_webdav_op_cursor_map", opCursors)
	}
	return applied, nil
}

func (e *Engine) pullOps(head *webdav.SyncHead, prefs ContentPrefs, st *Status) (int, error) {
	cursors := e.jsonMap("cloud_sync_webdav_op_cursor_map")
	stalls := e.jsonMap("cloud_sync_webdav_op_stall_map")
	received := 0
	devices := make([]string, 0, len(head.Devices))
	for device := range head.Devices {
		devices = append(devices, device)
	}
	sort.Strings(devices)
	for _, device := range devices {
		d := head.Devices[device]
		if device == e.cfg.DeviceID || d == nil || d.LatestOpSeq <= 0 {
			continue
		}
		lastSeq := cursors[device]
		if d.SnapshotOpSeq > lastSeq {
			continue // the snapshot carries these; apply it first
		}
		missing := 0
		stalledAt := int64(0)
		for seq := lastSeq + 1; seq <= d.LatestOpSeq; seq++ {
			rel := webdav.OpsPath + "/" + webdav.OpsFilename(device, seq)
			data, ok, err := e.client.GetFound(rel)
			if err != nil {
				return received, err
			}
			if !ok {
				// Ephemeral: missing batches are expected after compaction — but
				// a head claiming far more batches than the server holds (a
				// corrupt or hostile head.json) would turn into one GET per seq
				// forever. Stop after a run of misses and let the next head
				// rebuild settle it.
				missing++
				if missing > maxMissingOpsBatches {
					log.Printf("xclip: ops %s: %d consecutive missing batches from seq %d; stopping", device, missing, seq)
					break
				}
				lastSeq = seq
				continue
			}
			missing = 0
			var batch OpsBatch
			opened, okOpen := e.open(e2e.KindOps, data)
			if !okOpen || json.Unmarshal(opened, &batch) != nil || batch.DeviceID != device {
				lastSeq = seq
				continue
			}
			var entries []Item
			hydrateFailed := false
			for _, item := range batch.Entries {
				if hasSensitiveTag(item.Tags) || !prefs.Includes(item.ContentType) {
					continue
				}
				if err := e.hydrateItemBlobs(&item); err != nil {
					// The cursor must NOT move past this batch: the item would be
					// gone for good (pullSnapshots retries the same way by
					// dropping the digest). The items that did hydrate are
					// applied now — every apply is idempotent, so the retry
					// re-applies them harmlessly.
					hydrateFailed = true
					st.Skipped++
					continue
				}
				entries = append(entries, item)
			}
			received += e.applyRemoteChanges(entries, prefs)
			if hydrateFailed {
				stalledAt = seq
				break
			}
			if batch.Seq > lastSeq {
				lastSeq = batch.Seq
			}
			if seq > lastSeq {
				lastSeq = seq
			}
			cursors[device] = lastSeq
			e.saveJSONMap("cloud_sync_webdav_op_cursor_map", cursors)
		}
		if stalledAt > 0 {
			// A blob that is gone for good (server cleanup, a key change) would
			// otherwise pin this device's cursor forever and re-pull the same
			// batch every cycle: step over it after three tries. The owner's
			// next snapshot re-sends the item.
			if stalls[device]++; stalls[device] >= maxOpsStallCycles {
				log.Printf("xclip: ops %s: seq %d stalled %d cycles; stepping over it", device, stalledAt, stalls[device])
				stalls[device] = 0
				if stalledAt > lastSeq {
					lastSeq = stalledAt
				}
			}
		} else if stalls[device] != 0 {
			delete(stalls, device)
		}
		if lastSeq > cursors[device] {
			cursors[device] = lastSeq
		}
	}
	e.saveJSONMap("cloud_sync_webdav_op_cursor_map", cursors)
	e.saveJSONMap("cloud_sync_webdav_op_stall_map", stalls)
	return received, nil
}

// maxMissingOpsBatches bounds how many consecutive missing op batches one
// cycle asks the server for; maxOpsStallCycles is how many cycles a batch
// whose blobs will not hydrate holds the cursor back before it is stepped over.
const (
	maxMissingOpsBatches = 64
	maxOpsStallCycles    = 3
)

// ---- push ops ----

func (e *Engine) pushOpsBatches(deltas []Item, localSeq int64, head **webdav.SyncHead, headDirty *bool) (map[string]bool, error) {
	skipped := map[string]bool{}
	for start := 0; start < len(deltas); start += OpBatchSize {
		end := start + OpBatchSize
		if end > len(deltas) {
			end = len(deltas)
		}
		seq := localSeq + int64((start/OpBatchSize)+1)
		batch := OpsBatch{
			DeviceID: e.cfg.DeviceID, Seq: seq,
			UpdatedAt: e.cfg.NowFunc(), Entries: deltas[start:end],
		}
		body, err := json.Marshal(batch)
		if err != nil {
			return skipped, err
		}
		rel := webdav.OpsPath + "/" + webdav.OpsFilename(e.cfg.DeviceID, seq)
		if err := e.client.Put(rel, e.seal(e2e.KindOps, body)); err != nil {
			// One refused batch must not block the rest: skip it and its keys.
			for _, item := range deltas[start:end] {
				if key := SyncKeyFor(item); key != "" {
					skipped[key] = true
				}
			}
			continue
		}
		*headDirty = true
	}
	return skipped, nil
}

// ---- apply remote ----

// applyRemoteChanges lands wire items into the store (XClip's
// apply_remote_changes): tombstone items delete matching local entries;
// content items update an existing match or insert a new entry.
func (e *Engine) applyRemoteChanges(items []Item, prefs ContentPrefs) int {
	items = ValidateSyncItems(items)
	var tombs, live []Item
	for _, item := range items {
		if item.DeletedAt > 0 {
			tombs = append(tombs, item)
			continue
		}
		live = append(live, item)
	}
	// Deletions first: a batch that deletes content X and then re-copies X must
	// keep the newer copy (the freshness guard in applyTombstones decides), and
	// the content half below then sees the tombstones just recorded instead of
	// re-inserting what was deleted.
	applied := e.applyTombstones(tombs, prefs)
	// One tombstone lookup table for the content half (see tombIndex).
	e.tombIndex = e.loadTombIndex()
	for _, item := range live {
		if hasSensitiveTag(item.Tags) || !prefs.Includes(item.ContentType) {
			continue
		}
		effective := item.SortAt
		if effective <= 0 {
			effective = item.Timestamp
		}
		if effective <= 0 {
			effective = e.cfg.NowFunc()
		}
		remoteHash := item.ContentHash
		if remoteHash == 0 {
			remoteHash = ComputeSyncContentHash(item.ContentType, item.Content)
		}
		if strings.TrimSpace(item.Content) == "" {
			continue
		}
		// A local tombstone newer than the item wins (deleted after all).
		if remoteHash != 0 {
			tombAt := e.tombstoneDeletedAt(item.ContentType, remoteHash)
			if tombAt >= effective {
				continue
			}
		}
		existing, err := e.cfg.Store.FindByContent(item.Content, item.ContentType)
		if err != nil {
			continue
		}
		if existing != 0 {
			if e.updateFromSync(existing, item, effective) {
				applied++
			}
			if remoteHash != 0 {
				e.purgeTombstone(item.ContentType, remoteHash, effective)
			}
			continue
		}
		preview := item.Preview
		if strings.TrimSpace(preview) == "" {
			if item.ContentType == "image" {
				preview = "[Image Content]"
			} else {
				runes := []rune(item.Content)
				if len(runes) > 200 {
					runes = runes[:200]
				}
				preview = string(runes)
			}
		}
		entry := store.Entry{
			ContentType: item.ContentType, Content: item.Content,
			HTMLContent: item.HTMLContent, SourceApp: item.SourceApp,
			Timestamp: effective,
			CreatedAt: max64(item.CreatedAt, 0), LastUsedAt: item.LastUsedAt,
			SortAt: effective, Preview: preview, IsPinned: item.IsPinned,
			Tags: item.Tags, UseCount: item.UseCount,
			IsExternal:  item.ContentType == "image" || item.ContentType == "file" || item.ContentType == "video",
			PinnedOrder: item.PinnedOrder, ContentHash: remoteHash,
			TagsUpdatedAt: item.TagsUpdatedAt,
		}
		if entry.CreatedAt <= 0 {
			entry.CreatedAt = effective
		}
		id, err := e.cfg.Store.Insert(&entry)
		if err != nil {
			continue
		}
		if remoteHash != 0 {
			e.purgeTombstone(item.ContentType, remoteHash, effective)
		}
		applied++
		_ = id
	}
	return applied
}

// tombstoneScanPage is the page size of the deletion scan.
const tombstoneScanPage = 500

// applyTombstones records a batch's deletions and removes the local copies in
// ONE paged pass per content type. The per-tombstone version full-Listed the
// whole history — content and HTML columns included — once for EVERY
// tombstone, so a peer batch with a few hundred deletions meant hundreds of
// table reads and an unbounded allocation.
func (e *Engine) applyTombstones(items []Item, prefs ContentPrefs) int {
	pending := map[tombKey]int64{}
	var types []string
	seenType := map[string]bool{}
	for _, item := range items {
		if hasSensitiveTag(item.Tags) || !prefs.Includes(item.ContentType) {
			continue
		}
		hash := item.ContentHash
		if hash == 0 {
			hash = ComputeSyncContentHash(item.ContentType, item.Content)
		}
		if hash == 0 {
			continue
		}
		ts := max64(item.DeletedAt, item.SortAt)
		if ts <= 0 {
			ts = item.Timestamp
		}
		if ts <= 0 {
			ts = e.cfg.NowFunc()
		}
		if err := e.cfg.Store.RecordTombstone(item.ContentType, hash, ts); err != nil {
			continue
		}
		key := tombKey{item.ContentType, hash}
		if ts > pending[key] {
			pending[key] = ts
		}
		if !seenType[item.ContentType] {
			seenType[item.ContentType] = true
			types = append(types, item.ContentType)
		}
	}
	if len(pending) == 0 {
		return 0
	}
	deleted := 0
	for _, contentType := range types {
		var victims []int64
		for offset := 0; ; {
			entries, total, err := e.cfg.Store.List(store.ListFilter{
				ContentType: contentType, Limit: tombstoneScanPage, Offset: offset,
			})
			if err != nil || len(entries) == 0 {
				break
			}
			for _, entry := range entries {
				localTS := entry.SortAt
				if localTS == 0 {
					localTS = entry.Timestamp
				}
				ts, ok := pending[tombKey{contentType, entry.ContentHash}]
				if !ok {
					ts, ok = pending[tombKey{contentType, ComputeSyncContentHash(contentType, entry.Content)}]
				}
				if !ok || localTS > ts {
					continue // not deleted, or copied again after the deletion
				}
				if hasSensitiveTag(entry.Tags) {
					continue
				}
				victims = append(victims, entry.ID)
			}
			offset += len(entries)
			if offset >= total {
				break
			}
		}
		for _, id := range victims {
			if err := e.cfg.Store.Delete(id); err == nil {
				deleted++
			}
		}
	}
	return deleted
}

// entryTS is an entry's effective time: SortAt when set, else Timestamp. The
// freshness guards compare against it the same way the cursor window does.
func entryTS(e store.Entry) int64 {
	if e.SortAt != 0 {
		return e.SortAt
	}
	return e.Timestamp
}

// updateFromSync applies a remote item onto an existing local entry; true
// when something changed.
func (e *Engine) updateFromSync(id int64, item Item, effective int64) bool {
	existing, err := e.cfg.Store.Get(id)
	if err != nil {
		return false
	}
	if hasSensitiveTag(existing.Tags) {
		return false
	}
	changed := false
	if item.HTMLContent != nil && (existing.HTMLContent == nil || *existing.HTMLContent != *item.HTMLContent) {
		existing.HTMLContent = item.HTMLContent
		changed = true
	}
	if item.Content != existing.Content {
		existing.Content = item.Content
		changed = true
	}
	if item.Preview != "" && item.Preview != existing.Preview {
		existing.Preview = item.Preview
		changed = true
	}
	if item.SourceApp != "" && item.SourceApp != existing.SourceApp {
		existing.SourceApp = item.SourceApp
		changed = true
	}
	// Pin and use-count carry the remote_state_is_current guard (TieZ): a
	// STALE snapshot must not un-pin an entry the user pinned locally, nor
	// shrink a use count the local device has since grown. Only apply them
	// when the remote state is at least as fresh as the local one; use_count
	// takes the max either way (TieZ's use_count semantics).
	remoteCurrent := effective >= entryTS(existing)
	if remoteCurrent && item.IsPinned != existing.IsPinned {
		existing.IsPinned = item.IsPinned
		existing.PinnedOrder = item.PinnedOrder
		changed = true
	}
	if item.UseCount > existing.UseCount {
		existing.UseCount = item.UseCount
		changed = true
	}
	if len(item.Tags) > 0 && !sameTags(item.Tags, existing.Tags) {
		existing.Tags = item.Tags
		existing.TagsUpdatedAt = max64(item.TagsUpdatedAt, effective)
		changed = true
	}
	// Move the entry's time forward when the remote is newer (TieZ does this in
	// update_existing_entry_from_sync_inner): the list orders by SortAt, so a
	// remote recopy that stays behind its old timestamp never resurfaces.
	if effective > entryTS(existing) {
		existing.Timestamp = effective
		existing.SortAt = effective
		changed = true
	}
	// Merge the usage/creation stamps rather than dropping them: keep the
	// newest LastUsedAt and the oldest CreatedAt (TieZ merges both).
	if item.LastUsedAt > existing.LastUsedAt {
		existing.LastUsedAt = item.LastUsedAt
		changed = true
	}
	if item.CreatedAt > 0 && (existing.CreatedAt == 0 || item.CreatedAt < existing.CreatedAt) {
		existing.CreatedAt = item.CreatedAt
		changed = true
	}
	if changed {
		existing.ID = id
		if err := e.cfg.Store.Update(&existing); err != nil {
			return false
		}
	}
	return changed
}

func sameTags(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]bool{}
	for _, t := range a {
		set[t] = true
	}
	for _, t := range b {
		if !set[t] {
			return false
		}
	}
	return true
}

// ---- e2e sealing ----

func (e *Engine) seal(kind e2e.Kind, data []byte) []byte {
	if e.cfg.E2E == nil {
		return data
	}
	return e.cfg.E2E.Seal(kind, data)
}

func (e *Engine) open(kind e2e.Kind, data []byte) ([]byte, bool) {
	if e.cfg.E2E == nil {
		// No key: only plaintext reads.
		if e2e.IsSealed(data) {
			return nil, false
		}
		return data, true
	}
	if e2e.IsSealed(data) {
		return e.cfg.E2E.Open(kind, data)
	}
	return nil, false // a key is set: plaintext peers are skipped
}

func (e *Engine) putJSON(rel string, body []byte, kind e2e.Kind) error {
	return e.client.Put(rel, e.seal(kind, body))
}

// ---- settings snapshots (Task 5 fills the body) ----

// SettingsSnapshot is one device's settings file (XClip's
// WebDavSettingsSnapshot).
type SettingsSnapshot struct {
	DeviceID     string            `json:"device_id"`
	UpdatedAt    int64             `json:"updated_at"`
	Settings     map[string]string `json:"settings"`
	KeyUpdatedAt map[string]int64  `json:"key_updated_at,omitempty"`
}

// settingMtime is one key's (value fingerprint, changed-at) pair — the JSON
// shape of XClip's SettingMtimes (a tuple map).
type settingMtime struct {
	Fingerprint string
	ChangedAt   int64
}

func (m settingMtime) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]any{m.Fingerprint, m.ChangedAt})
}

func (m *settingMtime) UnmarshalJSON(data []byte) error {
	var pair [2]json.RawMessage
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}
	if err := json.Unmarshal(pair[0], &m.Fingerprint); err != nil {
		return err
	}
	var at int64
	if err := json.Unmarshal(pair[1], &at); err != nil {
		return err
	}
	m.ChangedAt = at
	return nil
}

// pushSettingsSnapshot uploads this device's eligible settings (with the
// per-key change times) and reports how many keys went.
func (e *Engine) pushSettingsSnapshot(now int64) (int, error) {
	local := e.collectSyncableSettings()
	mtimes := e.refreshSettingMtimes(now)
	snap := SettingsSnapshot{
		DeviceID: e.cfg.DeviceID, UpdatedAt: now,
		Settings: local, KeyUpdatedAt: map[string]int64{},
	}
	for key := range local {
		if mt, ok := mtimes[key]; ok {
			snap.KeyUpdatedAt[key] = mt.ChangedAt
		}
	}
	body, err := json.Marshal(snap)
	if err != nil {
		return 0, err
	}
	if err := e.putJSON(webdav.SettingsPathFor(e.cfg.DeviceID), body, e2e.KindSettings); err != nil {
		return 0, err
	}
	return len(local), nil
}

func (e *Engine) collectSyncableSettings() map[string]string {
	all, err := e.cfg.Store.SettingsAll()
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for key, value := range all {
		if settingSyncEligible(key) {
			out[key] = value
		}
	}
	return out
}

// refreshSettingMtimes stamps settings whose value changed since the last
// look. The first run has no history: existing values count as old (0), so a
// timed change from a peer wins over them.
func (e *Engine) refreshSettingMtimes(now int64) map[string]settingMtime {
	mtimes := e.loadSettingMtimes()
	firstRun := e.getSetting("cloud_sync_settings_mtimes") == ""
	dirty := firstRun
	for key, value := range e.collectSyncableSettings() {
		fp := settingFingerprint(value)
		if mt, ok := mtimes[key]; ok && mt.Fingerprint == fp {
			continue
		}
		changedAt := int64(0)
		if !firstRun {
			changedAt = now
		}
		mtimes[key] = settingMtime{Fingerprint: fp, ChangedAt: changedAt}
		dirty = true
	}
	if dirty {
		if data, err := json.Marshal(mtimes); err == nil {
			_ = e.setSetting("cloud_sync_settings_mtimes", string(data))
		}
	}
	return mtimes
}

func (e *Engine) loadSettingMtimes() map[string]settingMtime {
	raw := e.getSetting("cloud_sync_settings_mtimes")
	out := map[string]settingMtime{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func settingFingerprint(value string) string { return sha256Hex([]byte(value))[:16] }

// applySettingsSnapshot merges a peer's eligible settings, taking a value
// only where the peer's change is newer than this device's (a local change
// not uploaded yet is stamped by the refresh first). The adopted times are
// kept so the values do not count as local changes at the next refresh.
func (e *Engine) applySettingsSnapshot(snap SettingsSnapshot) int {
	// Stamp the local settings first (TieZ's refresh_setting_mtimes on the pull
	// path): a local edit that has not been pushed yet keeps its old change
	// time, so a peer's newer value would overwrite it and the un-pushed edit
	// is lost. Refreshing here marks the local edits as "now", which makes the
	// comparison below keep them.
	now := e.cfg.NowFunc()
	mtimes := e.refreshSettingMtimes(now)
	changedAt := func(key string) int64 {
		if ts, ok := snap.KeyUpdatedAt[key]; ok {
			return ts
		}
		return snap.UpdatedAt // old clients: their upload time stands in
	}
	changed := 0
	for key, value := range snap.Settings {
		if !settingSyncEligible(key) {
			continue
		}
		if changedAt(key) <= mtimes[key].ChangedAt {
			continue
		}
		old, ok, err := e.cfg.Store.SettingGet(key)
		if err == nil && ok && old == value {
			// Same value: adopt the time without writing.
			mtimes[key] = settingMtime{Fingerprint: settingFingerprint(value), ChangedAt: changedAt(key)}
			continue
		}
		if err := e.cfg.Store.SettingSet(key, value); err != nil {
			continue
		}
		mtimes[key] = settingMtime{Fingerprint: settingFingerprint(value), ChangedAt: changedAt(key)}
		changed++
	}
	if data, err := json.Marshal(mtimes); err == nil {
		_ = e.setSetting("cloud_sync_settings_mtimes", string(data))
	}
	return changed
}

// settingSyncEligible is XClip's is_setting_sync_eligible (sensitive keys,
// cloud_sync_* state and per-device keys never sync). It gates BOTH sides:
// collectSyncableSettings (upload) and applySettingsSnapshot (download).
func settingSyncEligible(key string) bool {
	switch key {
	case "mqtt_password", "mqtt_username", "cloud_sync_api_key",
		"cloud_sync_webdav_password", "e2e_key":
		return false // sensitive
	case "e2e_key_fingerprint":
		// Derived from the e2e key, which never leaves this device: a peer's
		// copy names a key this device does not have, and the settings page
		// would then show that fingerprint as its own.
		return false
	}
	if strings.HasPrefix(key, "cloud_sync_") {
		return false // per-device state
	}
	switch key {
	case "app.anon_id", "app.emoji_favorites", "app.last_ping_date", "app.ping_id",
		"app.window_width", "app.window_height", "app.tag_manager_size",
		"cloud_sync_enabled", "cloud_sync_auto", "cloud_sync_provider",
		"cloud_sync_server", "cloud_sync_interval_sec", "cloud_sync_snapshot_interval_min",
		"cloud_sync_cursor", "cloud_sync_webdav_url", "cloud_sync_webdav_username",
		"cloud_sync_webdav_base_path", "cloud_sync_content_prefs",
		"cloud_sync_webdav_local_seq", "cloud_sync_webdav_op_cursor_map",
		"cloud_sync_webdav_blob_cache", "cloud_sync_webdav_last_snapshot_push_at",
		"cloud_sync_webdav_last_snapshot_pull_at", "cloud_sync_webdav_last_head_rebuild_at",
		"cloud_sync_settings_applied_at", "mqtt_client_id", "mqtt_last_retained_sha256",
		"file_server_enabled", "file_server_port", "file_transfer_path",
		"app.last_edge_dock", "app.silent_start", "app.silent_start_mac_reset":
		return false
	}
	return true
}

func (e *Engine) pullSettings(head *webdav.SyncHead, st *Status) (int, error) {
	lastApplied := e.getInt("cloud_sync_settings_applied_at")
	var bestDevice string
	var bestTS int64
	devices := make([]string, 0, len(head.Devices))
	for device := range head.Devices {
		devices = append(devices, device)
	}
	sort.Strings(devices)
	for _, device := range devices {
		d := head.Devices[device]
		if device == e.cfg.DeviceID || d == nil || d.SettingsUpdatedAt <= 0 {
			continue
		}
		if d.SettingsUpdatedAt > bestTS {
			bestTS, bestDevice = d.SettingsUpdatedAt, device
		}
	}
	if bestDevice == "" || bestTS <= lastApplied {
		return 0, nil
	}
	data, ok, err := e.client.GetFound(webdav.SettingsPathFor(bestDevice))
	if err != nil || !ok {
		return 0, err
	}
	var snap SettingsSnapshot
	opened, okOpen := e.open(e2e.KindSettings, data)
	if !okOpen || json.Unmarshal(opened, &snap) != nil {
		st.Skipped++
		return 0, nil
	}
	if snap.UpdatedAt <= lastApplied {
		return 0, nil
	}
	changed := e.applySettingsSnapshot(snap)
	_ = e.setSetting("cloud_sync_settings_applied_at", fmt.Sprintf("%d", snap.UpdatedAt))
	if changed > 0 && e.cfg.OnSettingsApplied != nil {
		// The peer's settings are in the table now, but the running app still
		// holds the old ones in memory: tell it to reload. This is the
		// engine's goroutine — the callback owns the hop to its own thread.
		e.cfg.OnSettingsApplied()
	}
	return changed, nil
}

// ---- json map helpers ----

func (e *Engine) jsonMap(key string) map[string]int64 {
	raw := e.getSetting(key)
	out := map[string]int64{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (e *Engine) saveJSONMap(key string, m map[string]int64) {
	if data, err := json.Marshal(m); err == nil {
		_ = e.setSetting(key, string(data))
	}
}

func (e *Engine) jsonStringSetMap(key string) map[string]map[string]bool {
	raw := e.getSetting(key)
	out := map[string]map[string]bool{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (e *Engine) saveStringSetMap(key string, m map[string]map[string]bool) {
	if data, err := json.Marshal(m); err == nil {
		_ = e.setSetting(key, string(data))
	}
}

// loadTombIndex reads the whole tombstone table once into a map.
func (e *Engine) loadTombIndex() map[tombKey]int64 {
	rows, err := e.cfg.Store.TombstonesSince(0)
	if err != nil {
		return map[tombKey]int64{}
	}
	idx := make(map[tombKey]int64, len(rows))
	for _, t := range rows {
		idx[tombKey{t.ContentType, t.ContentHash}] = t.DeletedAt
	}
	return idx
}

func (e *Engine) tombstoneDeletedAt(contentType string, hash int64) int64 {
	if e.tombIndex != nil {
		return e.tombIndex[tombKey{contentType, hash}]
	}
	rows, err := e.cfg.Store.TombstonesSince(0)
	if err != nil {
		return 0
	}
	for _, t := range rows {
		if t.ContentType == contentType && t.ContentHash == hash {
			return t.DeletedAt
		}
	}
	return 0
}

func (e *Engine) purgeTombstone(contentType string, hash, at int64) {
	_ = e.cfg.Store.PurgeTombstone(contentType, hash, at)
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func sha256Sum(data []byte) [32]byte { return sha256.Sum256(data) }

func sha256Hex(data []byte) string {
	const hexDigits = "0123456789abcdef"
	sum := sha256Sum(data)
	var b [64]byte
	for i, v := range sum {
		b[2*i] = hexDigits[v>>4]
		b[2*i+1] = hexDigits[v&0xf]
	}
	return string(b[:])
}

// dataURLPayload splits a "data:<mime>;base64,<payload>" blob into its payload
// and reports whether the blob was a data URL at all.
func dataURLPayload(blob []byte) (string, bool) {
	if !bytes.HasPrefix(blob, []byte("data:")) {
		return "", false
	}
	rest := string(blob[5:])
	if i := strings.Index(rest, ","); i >= 0 {
		return rest[i+1:], true
	}
	return rest, true
}

func imageMime(data []byte) string {
	if len(data) > 3 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G' {
		return "png"
	}
	if len(data) > 2 && data[0] == 0xFF && data[1] == 0xD8 {
		return "jpeg"
	}
	if len(data) > 3 && data[0] == 'G' && data[1] == 'I' && data[2] == 'F' {
		return "gif"
	}
	if len(data) > 11 && string(data[8:12]) == "WEBP" {
		return "webp"
	}
	return "png"
}

func encodeBase64(data []byte) string {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var sb strings.Builder
	for i := 0; i < len(data); i += 3 {
		var n int
		switch {
		case i+2 < len(data):
			n = int(data[i])<<16 | int(data[i+1])<<8 | int(data[i+2])
			sb.WriteByte(alpha[n>>18&63])
			sb.WriteByte(alpha[n>>12&63])
			sb.WriteByte(alpha[n>>6&63])
			sb.WriteByte(alpha[n&63])
		case i+1 < len(data):
			n = int(data[i])<<16 | int(data[i+1])<<8
			sb.WriteByte(alpha[n>>18&63])
			sb.WriteByte(alpha[n>>12&63])
			sb.WriteByte(alpha[n>>6&63])
			sb.WriteByte('=')
		default:
			n = int(data[i]) << 16
			sb.WriteByte(alpha[n>>18&63])
			sb.WriteByte(alpha[n>>12&63])
			sb.WriteByte('=')
			sb.WriteByte('=')
		}
	}
	return sb.String()
}

// StoreForTest exposes the engine's store (acceptance tests seed entries
// through it).
func (e *Engine) StoreForTest() *store.Store { return e.cfg.Store }

// WakePending reports whether a RequestSync wake is queued (the recovery
// path asserts it).
func (e *Engine) WakePending() bool {
	return len(e.wake) > 0
}

// cleanupLocalOps deletes the device's op batch files at or below maxSeq
// (XClip's cleanup_local_webdav_ops, called right after a snapshot push).
// A missing collection or an unreadable listing is a no-op: compaction is
// housekeeping, never a sync failure.
func (e *Engine) cleanupLocalOps(opsPath string, maxSeq int64) {
	if maxSeq <= 0 {
		return
	}
	names, err := e.client.ListDevices(opsPath)
	if err != nil {
		return
	}
	prefix := e.cfg.DeviceID + "__"
	for _, name := range names {
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		seqText := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
		var seq int64
		if _, err := fmt.Sscanf(seqText, "%d", &seq); err != nil {
			continue
		}
		if seq > maxSeq {
			continue
		}
		_ = e.client.Delete(opsPath + "/" + name)
	}
}
