package syncsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xclip/internal/e2e"
	"xclip/internal/store"
	"xclip/internal/webdav"
)

// fakeDAV is the webdav package's in-memory server (same shape, local so the
// engine tests do not import webdav's test file).
type fakeDAV struct {
	files map[string][]byte
	colls map[string]bool
	srv   *httptest.Server
}

func newFakeDAV(t *testing.T) *fakeDAV {
	f := &fakeDAV{files: map[string][]byte{}, colls: map[string]bool{"": true}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case "MKCOL":
			f.colls[path] = true
			w.WriteHeader(http.StatusCreated)
		case "PUT":
			body := make([]byte, r.ContentLength)
			r.Body.Read(body)
			f.files[path] = body
			w.WriteHeader(http.StatusCreated)
		case "GET":
			data, ok := f.files[path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			w.Write(data)
		case "DELETE":
			delete(f.files, path)
			w.WriteHeader(http.StatusNoContent)
		case "PROPFIND":
			prefix := path + "/"
			var sb strings.Builder
			sb.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
			sb.WriteString(`<d:response><d:href>` + path + `/</d:href></d:response>`)
			for name := range f.files {
				if strings.HasPrefix(name, prefix) {
					child := strings.TrimPrefix(name, prefix)
					if child != "" && !strings.Contains(child, "/") {
						sb.WriteString(`<d:response><d:href>` + name + `</d:href></d:response>`)
					}
				}
			}
			sb.WriteString(`</d:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			w.Write([]byte(sb.String()))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func testEngine(t *testing.T, f *fakeDAV, deviceID string) (*Engine, *store.Store) {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	clock := &testClock{now: 1_700_000_000_000}
	e := NewEngine(Config{
		DeviceID: deviceID, Enabled: true,
		URL: f.srv.URL, BasePath: "xclip-sync",
		Store: s, Secrets: s, DataDir: t.TempDir(),
		NowFunc: clock.Now,
	})
	return e, s
}

// testClock is a monotonic fake clock: every Now() advances by a millisecond,
// so successive cycles read as distinct instants (the wire format is
// millisecond-resolution and the rules compare timestamps).
type testClock struct{ now int64 }

func (c *testClock) Now() int64 {
	c.now++
	return c.now
}

func seedSynced(t *testing.T, s *store.Store, content string, ts int64) store.Entry {
	t.Helper()
	e := seedEntry(t, s, &store.Entry{
		ContentType: "text", Content: content, Preview: content,
		SourceApp: "notepad.exe", Timestamp: ts, CreatedAt: ts, SortAt: ts,
		ContentHash: ComputeSyncContentHash("text", content),
	})
	return e
}

func TestSyncOnceFullCycle(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	seedSynced(t, s, "first", 1000)
	seedSynced(t, s, "second", 2000)

	st, err := e.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "idle" {
		t.Fatalf("state = %s (err %v)", st.State, st.LastError)
	}
	// The ops batch (2) plus the startup snapshot (2) both carry the items.
	if st.Uploaded != 4 {
		t.Fatalf("uploaded = %d, want 4 (ops 2 + snapshot 2)", st.Uploaded)
	}
	// Collections exist.
	for _, c := range []string{"xclip-sync/devices", "xclip-sync/ops", "xclip-sync/blobs", "xclip-sync/settings"} {
		if !f.colls[c] {
			t.Fatalf("missing collection %s", c)
		}
	}
	// The head exists and knows this device.
	headData, ok := f.files["xclip-sync/head.json"]
	if !ok {
		t.Fatal("head.json not uploaded")
	}
	head, ok := webdav.ParseHead(headData)
	if !ok || head.Devices["dev-a"] == nil {
		t.Fatalf("head = %s", headData)
	}
	// The snapshot carries both items (the ops batches were pushed
	// first, then compacted away by the snapshot — XClip's ordering:
	// cleanup_local_webdav_ops runs right after the snapshot push).
	snapKey := "xclip-sync/devices/dev-a.json"
	snapData, ok := f.files[snapKey]
	if !ok {
		t.Fatalf("snapshot missing; files: %v", keys(f.files))
	}
	var snap DeviceSnapshot
	if err := json.Unmarshal(snapData, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.DeviceID != "dev-a" || len(snap.Entries) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	// The local index recorded both pushes.
	index, _ := s.LocalSyncIndex()
	if len(index) != 2 {
		t.Fatalf("index = %v", index)
	}
	// The cursor moved.
	if e.getInt("cloud_sync_cursor") == 0 {
		t.Fatal("cursor not set")
	}
	// A second SyncOnce with no changes pushes nothing.
	st2, err := e.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st2.Uploaded != 0 {
		t.Fatalf("second cycle uploaded %d, want 0", st2.Uploaded)
	}
}

func TestSyncOnceSecondDeviceReceives(t *testing.T) {
	f := newFakeDAV(t)
	ea, sa := testEngine(t, f, "dev-a")
	seedSynced(t, sa, "from a", 1000)
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	eb, sb := testEngine(t, f, "dev-b")
	st, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Received != 1 {
		t.Fatalf("received = %d, want 1", st.Received)
	}
	// The entry landed in dev-b's store.
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	if len(entries) != 1 || entries[0].Content != "from a" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestTombstoneSyncs(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	entry := seedSynced(t, s, "doomed", 1000)
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// Delete locally: the tombstone travels on the next cycle.
	if err := s.Delete(entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// The tombstone travels in the second ops batch (the first carried the
	// entry itself; seq 1's file holds the pre-delete state).
	var found bool
	for name, data := range f.files {
		if !strings.HasPrefix(name, "xclip-sync/ops/dev-a__") {
			continue
		}
		var batch OpsBatch
		if json.Unmarshal(data, &batch) != nil {
			continue
		}
		for _, item := range batch.Entries {
			if item.DeletedAt > 0 {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("tombstone not in any ops batch; files: %v", keys(f.files))
	}
	// A peer applies it and deletes its copy.
	eb, sb := testEngine(t, f, "dev-b")
	seedSynced(t, sb, "doomed", 1000) // same content, same hash
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	for _, en := range entries {
		if en.Content == "doomed" {
			t.Fatal("peer kept the tombstoned entry")
		}
	}
}

func TestHeadCorruptRebuilds(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	f.files["xclip-sync/head.json"] = []byte(`{{{ corrupt`)
	seedSynced(t, s, "x", 1)
	st, err := e.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "idle" {
		t.Fatalf("state = %s", st.State)
	}
	// The head was rewritten validly.
	head, ok := webdav.ParseHead(f.files["xclip-sync/head.json"])
	if !ok || head.Devices["dev-a"] == nil {
		t.Fatalf("head after rebuild = %s", f.files["xclip-sync/head.json"])
	}
}

func TestBlobFailureDoesNotFailCycle(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	// A long content item becomes a blob; make blob PUTs fail.
	long := strings.Repeat("x", BlobThresholdContent+100)
	seedSynced(t, s, long, 1000)
	// Refuse every PUT under blobs/.
	orig := f.files
	_ = orig
	blockBlobs(t, f)
	st, err := e.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Skipped != 1 {
		t.Fatalf("skipped = %d, want 1", st.Skipped)
	}
	// The item was NOT recorded as pushed (its key is absent from the index).
	index, _ := s.LocalSyncIndex()
	for key := range index {
		if strings.HasPrefix(key, "text:") {
			t.Fatalf("skipped item recorded in the index: %s", key)
		}
	}
}

func blockBlobs(t *testing.T, f *fakeDAV) {
	t.Helper()
	// Wrap the server: PUTs under /blobs/ return 500.
	inner := f.srv.Config.Handler
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.Contains(r.URL.Path, "/blobs/") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

func TestSeqAlignsToHead(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	// A head that remembers this device past 5 ops (a reinstall).
	head := &webdav.SyncHead{Devices: map[string]*webdav.DeviceHead{
		"dev-a": {LatestOpSeq: 5, SnapshotOpSeq: 5},
	}}
	body, _ := head.Marshal()
	f.files["xclip-sync/head.json"] = body
	seedSynced(t, s, "after reinstall", 1)
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// The local seq moved up (the ops file is numbered 6+; the first
	// cycle's snapshot then compacts it away — XClip's ordering).
	snapData, ok := f.files["xclip-sync/devices/dev-a.json"]
	if !ok {
		t.Fatalf("snapshot missing; files: %v", keys(f.files))
	}
	var snap DeviceSnapshot
	if err := json.Unmarshal(snapData, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.LatestOpSeq < 5 {
		t.Fatalf("snapshot seq = %d, want >= 5", snap.LatestOpSeq)
	}
	seq := e.getInt("cloud_sync_webdav_local_seq")
	if seq < 5 {
		t.Fatalf("local seq = %d, want >= 5", seq)
	}
}

func TestSettingsSyncEligible(t *testing.T) {
	if !settingSyncEligible("app.language") {
		t.Fatal("language should sync")
	}
	if settingSyncEligible("cloud_sync_webdav_url") {
		t.Fatal("per-device state should not sync")
	}
	if settingSyncEligible("e2e_key") {
		t.Fatal("the key should not sync")
	}
	if settingSyncEligible("e2e_key_fingerprint") {
		t.Fatal("the key fingerprint should not sync: it is derived from a secret that never leaves the device")
	}
	if settingSyncEligible("mqtt_client_id") {
		t.Fatal("the client id should not sync")
	}
}

func TestApplyRemoteChangesInsertsAndUpdates(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	prefs := ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true}
	// Insert path.
	n := e.applyRemoteChanges([]Item{{
		ContentType: "text", Content: "remote entry", Preview: "remote entry",
		SourceApp: "phone", Timestamp: 5000,
	}}, prefs)
	if n != 1 {
		t.Fatalf("applied = %d, want 1", n)
	}
	// Update path: same content, new preview/source.
	n = e.applyRemoteChanges([]Item{{
		ContentType: "text", Content: "remote entry", Preview: "new preview",
		SourceApp: "laptop", Timestamp: 6000, SortAt: 6000,
	}}, prefs)
	entries, _, _ := s.List(store.ListFilter{Limit: 10})
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1 (update, not insert)", len(entries))
	}
	if entries[0].Preview != "new preview" || entries[0].SourceApp != "laptop" {
		t.Fatalf("update did not land: %+v", entries[0])
	}
	if n != 1 {
		t.Fatalf("update applied = %d, want 1", n)
	}
	// Sensitive-tagged remote items never land.
	n = e.applyRemoteChanges([]Item{{
		ContentType: "text", Content: "secret", Preview: "s", Tags: []string{"sensitive"}, Timestamp: 7000,
	}}, prefs)
	if n != 0 {
		t.Fatalf("sensitive applied = %d", n)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSettingsSnapshotRoundTrip(t *testing.T) {
	f := newFakeDAV(t)
	ea, sa := testEngine(t, f, "dev-a")
	// dev-a changes an eligible setting and syncs (the snapshot carries it).
	if err := sa.SettingSet("app.language", "en"); err != nil {
		t.Fatal(err)
	}
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// The settings file exists for dev-a.
	data, ok := f.files["xclip-sync/settings/dev-a.json"]
	if !ok {
		t.Fatalf("settings snapshot missing; files: %v", keys(f.files))
	}
	var snap SettingsSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.DeviceID != "dev-a" || snap.Settings["app.language"] != "en" {
		t.Fatalf("snapshot = %+v", snap)
	}
	// First run: every existing value is stamped 0 (XClip's first_run rule —
	// a peer's timed change then wins over them).
	ts, ok := snap.KeyUpdatedAt["app.language"]
	if !ok {
		t.Fatal("key_updated_at missing")
	}
	if ts != 0 {
		t.Fatalf("first-run stamp = %d, want 0", ts)
	}
	// dev-b's first pull: the zero stamp applies nothing (XClip's first-run
	// rule) — but the head records dev-a's settings head.
	eb, sb := testEngine(t, f, "dev-b")
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	headData := f.files["xclip-sync/head.json"]
	var head webdav.SyncHead
	_ = json.Unmarshal(headData, &head)
	if head.Devices["dev-a"] == nil || head.Devices["dev-a"].SettingsUpdatedAt == 0 {
		t.Fatalf("head settings_updated_at missing: %s", headData)
	}
	// dev-a changes the setting AGAIN and forces a snapshot (settings travel
	// with snapshots): the change is stamped at its clock, and dev-b's next
	// pull applies it.
	if err := sa.SettingSet("app.language", "fr"); err != nil {
		t.Fatal(err)
	}
	if _, err := ea.SyncOnce(true); err != nil {
		t.Fatal(err)
	}
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	v, ok, _ := sb.SettingGet("app.language")
	if !ok || v != "fr" {
		t.Fatalf("dev-b language = %q, %v", v, ok)
	}
	// A local change newer than the peer's wins: dev-b sets zh and syncs
	// (stamping its change), then dev-a syncs — dev-a must NOT revert.
	if err := sb.SettingSet("app.language", "zh"); err != nil {
		t.Fatal(err)
	}
	if _, err := eb.SyncOnce(true); err != nil {
		t.Fatal(err)
	}
	if _, err := ea.SyncOnce(true); err != nil {
		t.Fatal(err)
	}
	vA, _, _ := sa.SettingGet("app.language")
	if vA != "zh" {
		t.Fatalf("dev-a reverted to %q; the newer local change should win", vA)
	}
}

func TestSettingsEligibleKeys(t *testing.T) {
	// Per-device state and secrets never travel; behaviour keys do.
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	for key, value := range map[string]string{
		"app.language":          "en",
		"cloud_sync_webdav_url": "https://x/",
		"mqtt_client_id":        "xclip_abc",
		"e2e_key":               "AAECAwQF",
		"app.hotkey":            "Alt+G",
		"cloud_sync_cursor":     "123",
	} {
		if err := s.SettingSet(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	data := f.files["xclip-sync/settings/dev-a.json"]
	var snap SettingsSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Settings["cloud_sync_webdav_url"]; ok {
		t.Fatal("per-device url synced")
	}
	if _, ok := snap.Settings["mqtt_client_id"]; ok {
		t.Fatal("client id synced")
	}
	if _, ok := snap.Settings["e2e_key"]; ok {
		t.Fatal("key synced")
	}
	if _, ok := snap.Settings["cloud_sync_cursor"]; ok {
		t.Fatal("cursor synced")
	}
	if snap.Settings["app.language"] != "en" || snap.Settings["app.hotkey"] != "Alt+G" {
		t.Fatalf("behaviour keys missing: %+v", snap.Settings)
	}
}

func TestE2ESealedFilesSkipPlaintext(t *testing.T) {
	f := newFakeDAV(t)
	keysA, _ := e2e.Parse("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8")
	ea, sa := testEngine(t, f, "dev-a")
	ea.cfg.E2E = keysA
	seedSynced(t, sa, "sealed world", 1000)
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// Every uploaded file except head.json is a TZE1 box.
	for name, data := range f.files {
		if name == "xclip-sync/head.json" {
			continue
		}
		if !strings.HasPrefix(string(data), "TZE1") {
			t.Fatalf("%s is plaintext with a key set: %q", name, truncate(string(data), 40))
		}
	}
	// dev-b without the key skips everything (counts skips, lands nothing).
	eb, sb := testEngine(t, f, "dev-b")
	st, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Received != 0 {
		t.Fatalf("keyless peer received %d", st.Received)
	}
	if st.Skipped == 0 {
		t.Fatal("keyless peer recorded no skips")
	}
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	if len(entries) != 0 {
		t.Fatalf("keyless peer stored %+v", entries)
	}
}

func TestE2ERoundTripSameKey(t *testing.T) {
	f := newFakeDAV(t)
	keysA, _ := e2e.Parse("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8")
	keysB, _ := e2e.Parse("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8")
	ea, sa := testEngine(t, f, "dev-a")
	ea.cfg.E2E = keysA
	seedSynced(t, sa, "shared secret", 1000)
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	eb, sb := testEngine(t, f, "dev-b")
	eb.cfg.E2E = keysB
	st, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Received != 1 {
		t.Fatalf("received = %d, want 1", st.Received)
	}
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	if len(entries) != 1 || entries[0].Content != "shared secret" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestBlobUploadForImages(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	// A real image file on disk.
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if err := os.WriteFile(img, png, 0o644); err != nil {
		t.Fatal(err)
	}
	entry := seedEntry(t, s, &store.Entry{
		ContentType: "image", Content: img, Preview: "[Image Content]",
		SourceApp: "snip", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	items := EntriesToItems([]store.Entry{entry}, ContentPrefs{Text: true, Image: true, FilePath: true, Emoji: true})
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	skipped, err := e.pushBlobs(&items)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v", skipped)
	}
	if items[0].ContentBlobHash == "" {
		t.Fatal("image item lost its blob hash")
	}
	if items[0].Content != "" {
		t.Fatal("image content should move to the blob")
	}
	// The blob file exists under blobs/<prefix>/image_<hash>.blob.
	var found bool
	for name := range f.files {
		if strings.HasPrefix(name, "xclip-sync/blobs/") && strings.Contains(name, "image_") {
			found = true
		}
	}
	if !found {
		t.Fatalf("blob file missing: %v", keys(f.files))
	}
	// Long text becomes a content blob too.
	long := strings.Repeat("y", BlobThresholdContent+10)
	longItems := []Item{{ContentType: "text", Content: long, Timestamp: 2, Preview: "long"}}
	if _, err := e.pushBlobs(&longItems); err != nil {
		t.Fatal(err)
	}
	if longItems[0].ContentBlobHash == "" || longItems[0].Content != "" {
		t.Fatalf("long text blob: %+v", longItems[0])
	}
}

func TestImageHydrationWritesAttachment(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if err := os.WriteFile(img, png, 0o644); err != nil {
		t.Fatal(err)
	}
	entry := seedEntry(t, s, &store.Entry{
		ContentType: "image", Content: img, Preview: "[Image Content]",
		SourceApp: "snip", Timestamp: 1, CreatedAt: 1, SortAt: 1,
	})
	e.cfg.DataDir = dir
	items := EntriesToItems([]store.Entry{entry}, ContentPrefs{Image: true, Text: true, FilePath: true, Emoji: true})
	if _, err := e.pushBlobs(&items); err != nil {
		t.Fatal(err)
	}
	// Hydrate into a fresh item (as a peer would).
	peer := items[0]
	if err := e.hydrateItemBlobs(&peer); err != nil {
		t.Fatal(err)
	}
	if peer.ContentType != "image" {
		t.Fatal("hydration lost the type")
	}
	if _, err := os.Stat(peer.Content); err != nil {
		t.Fatalf("hydrated image not a file: %q (%v)", peer.Content, err)
	}
	// The blob round-trip used to write the data URL's base64 TEXT into the
	// img_*.png, so Stat passed while the peer's "picture" was a text file.
	// Assert the magic bytes: the attachment must start with the PNG header.
	got, err := os.ReadFile(peer.Content)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 4 || got[0] != 0x89 || got[1] != 'P' || got[2] != 'N' || got[3] != 'G' {
		t.Fatalf("hydrated image is not PNG bytes: %q...", string(got[:min(24, len(got))]))
	}
}

func TestRichHTMLResourcesRewritten(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "pic.png")
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if err := os.WriteFile(img, png, 0o644); err != nil {
		t.Fatal(err)
	}
	html := `<p>hi</p><img src="` + filepath.ToSlash(img) + `" alt="x"><!--TIEZ_RICH_IMAGE:` + filepath.ToSlash(img) + `-->`
	out := RewriteRichHTMLResources(html)
	if !strings.Contains(out, "data:image/png;base64,") {
		t.Fatalf("local paths not inlined: %s", out)
	}
	if strings.Contains(out, filepath.ToSlash(img)) {
		t.Fatalf("a local path survived: %s", out)
	}
	// Remote and data sources survive untouched.
	remote := `<img src="https://x/y.png">`
	if RewriteRichHTMLResources(remote) != remote {
		t.Fatal("remote src rewritten")
	}
	// The fallback comment with a data payload is left alone.
	fallback := `<!--TIEZ_RICH_IMAGE:data:image/png;base64,AA-->`
	if RewriteRichHTMLResources(fallback) != fallback {
		t.Fatal("data fallback rewritten")
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func TestSyncOnceSingleFlight(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	// A slow server: every request blocks until released.
	release := make(chan struct{})
	inner := f.srv.Config.Handler
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		inner.ServeHTTP(w, r)
	})
	seedSynced(t, s, "single flight", 1000)
	done := make(chan struct{})
	var first Status
	go func() {
		first, _ = e.SyncOnce(false)
		close(done)
	}()
	// While the first cycle runs, a second request merges (returns the
	// running status, does not block, does not run concurrently).
	time.Sleep(100 * time.Millisecond)
	second, _ := e.SyncOnce(false)
	if second.State != "syncing" && second.State != "" {
		t.Fatalf("merged call returned %+v, want the running status", second)
	}
	e.mu.Lock()
	pending := e.pending
	e.mu.Unlock()
	if !pending {
		t.Fatal("the merged request did not set pending")
	}
	close(release)
	<-done
	if first.State != "idle" {
		t.Fatalf("first cycle = %+v", first)
	}
	// The pending cycle ran: the engine is no longer running and a fresh
	// SyncOnce works.
	e.mu.Lock()
	running := e.running
	e.mu.Unlock()
	if running {
		t.Fatal("engine still running after the cycles")
	}
	st, err := e.SyncOnce(false)
	if err != nil || st.State != "idle" {
		t.Fatalf("post-cycle = %+v %v", st, err)
	}
}

func TestHeadMergeBeforePut(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	seedSynced(t, s, "head merge", 1000)
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// A peer writes its own device section into the head between cycles.
	headData := f.files["xclip-sync/head.json"]
	var head webdav.SyncHead
	if err := json.Unmarshal(headData, &head); err != nil {
		t.Fatal(err)
	}
	head.Devices["dev-peer"] = &webdav.DeviceHead{LatestOpSeq: 9, SnapshotUpdatedAt: 5}
	peerBody, _ := head.Marshal()
	f.files["xclip-sync/head.json"] = peerBody
	// dev-a's next cycle must keep dev-peer's section (merge-before-PUT).
	seedSynced(t, s, "head merge two", 2000)
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	finalData := f.files["xclip-sync/head.json"]
	var final webdav.SyncHead
	if err := json.Unmarshal(finalData, &final); err != nil {
		t.Fatal(err)
	}
	if final.Devices["dev-peer"] == nil || final.Devices["dev-peer"].LatestOpSeq != 9 {
		t.Fatalf("peer's head section lost: %s", finalData)
	}
	if final.Devices["dev-a"] == nil || final.Devices["dev-a"].LatestOpSeq < 1 {
		t.Fatalf("own head section lost: %s", finalData)
	}
}

func TestPrefsWidenedRepulls(t *testing.T) {
	f := newFakeDAV(t)
	ea, sa := testEngine(t, f, "dev-a")
	// dev-a syncs with files OFF (the default prefs have FilePath on; turn
	// it off to make the first pull narrow).
	_ = sa.SettingSet("cloud_sync_content_prefs", `{"text":true,"image":true,"file_path":false,"emoji":true}`)
	seedSynced(t, sa, "narrow world", 1000)
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// dev-b pulls with the SAME narrow prefs.
	eb, sb := testEngine(t, f, "dev-b")
	_ = sb.SettingSet("cloud_sync_content_prefs", `{"text":true,"image":true,"file_path":false,"emoji":true}`)
	st, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Received != 1 {
		t.Fatalf("first pull received %d", st.Received)
	}
	// dev-a widens and pushes a new entry; dev-b widens too — its widened
	// prefs must clear the cursors so dev-a's new snapshot re-arrives even
	// though the digests recorded the old entries.
	_ = sa.SettingSet("cloud_sync_content_prefs", `{"text":true,"image":true,"file_path":true,"emoji":true}`)
	seedSynced(t, sa, "after the widen", 2000)
	if _, err := ea.SyncOnce(true); err != nil {
		t.Fatal(err)
	}
	_ = sb.SettingSet("cloud_sync_content_prefs", `{"text":true,"image":true,"file_path":true,"emoji":true}`)
	stB, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if stB.Received == 0 {
		t.Fatalf("widened pull received nothing: %+v", stB)
	}
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	var sawNew bool
	for _, en := range entries {
		if en.Content == "after the widen" {
			sawNew = true
		}
	}
	if !sawNew {
		t.Fatalf("the widened pull lost the new entry: %+v", entries)
	}
}

func TestCleanupLocalOpsDeletesOldBatches(t *testing.T) {
	// XClip's cleanup_local_webdav_ops: after a snapshot push the device's
	// op batches at or below the head seq are deleted; newer ones stay.
	f := newFakeDAV(t)
	engine, _ := testEngine(t, f, "dev-cleanup")
	opsPath := webdav.OpsPath
	device := engine.cfg.DeviceID
	// Seed op files: seq 1, 2, 3 (zero-padded 20 like OpsFilename).
	for _, seq := range []int64{1, 2, 3} {
		rel := opsPath + "/" + webdav.OpsFilename(device, seq)
		if err := engine.client.Put(rel, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	engine.cleanupLocalOps(opsPath, 2)
	names, err := engine.client.ListDevices(opsPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("DBG names=%v", names)
	kept := map[string]bool{}
	for _, n := range names {
		kept[n] = true
	}
	if kept[webdav.OpsFilename(device, 1)] {
		t.Fatal("seq 1 should be deleted")
	}
	if !kept[webdav.OpsFilename(device, 3)] {
		t.Fatal("seq 3 should survive")
	}
	// A missing collection is a no-op, not an error.
	engine.cleanupLocalOps("nosuch", 5)
}

// TestFetchSyncableIncludesTagEdits: a tag edit leaves sort_at alone, so the
// cursor window used to miss it until the next periodic snapshot (up to 12h on
// another device). SetTags stamps tags_updated_at; fetchSyncable must treat a
// tag edit newer than the cursor as syncable.
func TestFetchSyncableIncludesTagEdits(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	old := seedEntry(t, s, &store.Entry{
		ContentType: "text", Content: "old", Preview: "old",
		Timestamp: 1000, CreatedAt: 1000, SortAt: 1000,
	})
	// Tag it long after its sort_at — the cursor is past SortAt.
	if err := s.SetTags(old.ID, []string{"urgent"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TagsUpdatedAt == 0 {
		t.Fatal("SetTags did not stamp tags_updated_at")
	}
	// Cursor strictly after SortAt/Timestamp but at-or-before the tag edit.
	list, err := e.fetchSyncable(got.TagsUpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range list {
		if it.ID == old.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("tag-edited entry missed by the cursor window")
	}
}

// TestSnapshotCarriesTombstones: the device that CAPTURED an entry deletes it,
// and the cycle that pushes the deletion also pushes a snapshot (the 5-minute
// delta floor) which then deletes the ops batches. A peer that had not pulled
// them skips straight to the snapshot, so the snapshot has to carry the
// deletion — and the tombstone must key on the wire hash, not the local one
// (the captured row stores store.CalcTextHash).
func TestSnapshotCarriesTombstones(t *testing.T) {
	f := newFakeDAV(t)
	now := int64(1_700_000_000_000)
	newEngine := func(deviceID string) (*Engine, *store.Store) {
		s, err := store.Open("")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return NewEngine(Config{
			DeviceID: deviceID, Enabled: true,
			URL: f.srv.URL, BasePath: "xclip-sync",
			Store: s, Secrets: s, DataDir: t.TempDir(),
			NowFunc: func() int64 { return now },
		}), s
	}
	ea, sa := newEngine("dev-a")
	id, err := sa.Insert(&store.Entry{
		ContentType: "text", Content: "doomed", Preview: "doomed",
		SourceApp: "notepad.exe", Timestamp: 1000, CreatedAt: 1000, SortAt: 1000,
		ContentHash: store.CalcTextHash("doomed"), // what the capture pipeline stores
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	eb, sb := newEngine("dev-b")
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	if len(entries) != 1 || entries[0].Content != "doomed" {
		t.Fatalf("peer did not receive the entry: %+v", entries)
	}
	// A deletes it; past the delta floor the next cycle also pushes a snapshot.
	if err := sa.Delete(id); err != nil {
		t.Fatal(err)
	}
	now += 10 * 60 * 1000
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	var snap DeviceSnapshot
	if err := json.Unmarshal(f.files["xclip-sync/devices/dev-a.json"], &snap); err != nil {
		t.Fatal(err)
	}
	want := ComputeSyncContentHash("text", "doomed")
	if len(snap.Tombstones) != 1 || snap.Tombstones[0].ContentHash != want || snap.Tombstones[0].DeletedAt == 0 {
		t.Fatalf("snapshot tombstones = %+v, want one keyed on %d", snap.Tombstones, want)
	}
	// The peer's copy goes away through the snapshot alone.
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	entries, _, _ = sb.List(store.ListFilter{Limit: 10})
	for _, en := range entries {
		if en.Content == "doomed" {
			t.Fatal("peer kept the entry the snapshot tombstoned")
		}
	}
}

// TestPullOpsRetriesFailedHydration: an ops item whose blob will not hydrate
// must not push the cursor past its batch — the item used to be dropped for
// good while the cursor advanced. After maxOpsStallCycles cycles the batch is
// stepped over so a blob that is gone for good cannot pin the cursor forever.
func TestPullOpsRetriesFailedHydration(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-b")
	head := webdav.SyncHead{Devices: map[string]*webdav.DeviceHead{"dev-a": {LatestOpSeq: 1}}}
	headData, err := head.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f.files["xclip-sync/head.json"] = headData
	batch := OpsBatch{
		DeviceID: "dev-a", Seq: 1, UpdatedAt: 1,
		Entries: []Item{{
			ContentType: "text", ContentBlobHash: "deadbeef", Timestamp: 1000,
			SortAt: 1000, Preview: "p",
		}},
	}
	batchData, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	f.files["xclip-sync/"+webdav.OpsPath+"/"+webdav.OpsFilename("dev-a", 1)] = batchData

	for cycle := 1; cycle <= maxOpsStallCycles-1; cycle++ {
		st, err := e.SyncOnce(false)
		if err != nil {
			t.Fatalf("cycle %d: %v", cycle, err)
		}
		if st.Skipped == 0 {
			t.Fatalf("cycle %d: skipped = 0, want the failed hydration counted", cycle)
		}
		if got := e.jsonMap("cloud_sync_webdav_op_cursor_map")["dev-a"]; got != 0 {
			t.Fatalf("cycle %d: cursor = %d, want it held before the failed batch", cycle, got)
		}
	}
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	if got := e.jsonMap("cloud_sync_webdav_op_cursor_map")["dev-a"]; got != 1 {
		t.Fatalf("cursor after %d stalled cycles = %d, want the batch stepped over", maxOpsStallCycles, got)
	}
	entries, _, _ := s.List(store.ListFilter{Limit: 10})
	if len(entries) != 0 {
		t.Fatalf("unhydrated item was stored: %+v", entries)
	}
}

// TestPullSettingsNotifiesApp: a pull that writes a peer's settings has to
// tell the running app to reload them (hotkeys, theme, pipeline, language
// otherwise stay stale and the next local save writes the stale in-memory
// struct back over the peer's values). It fires once per changing pull and
// stays silent when nothing changed.
func TestPullSettingsNotifiesApp(t *testing.T) {
	f := newFakeDAV(t)
	ea, sa := testEngine(t, f, "dev-a")
	eb, sb := testEngine(t, f, "dev-b")
	if err := sa.SettingSet("app.language", "en"); err != nil {
		t.Fatal(err)
	}
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// dev-a changes the setting again and forces a snapshot: the change is
	// stamped at dev-a's clock, so dev-b's pull adopts it.
	if err := sa.SettingSet("app.language", "fr"); err != nil {
		t.Fatal(err)
	}
	if _, err := ea.SyncOnce(true); err != nil {
		t.Fatal(err)
	}

	applied := 0
	eb.cfg.OnSettingsApplied = func() { applied++ }
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("callback fired %d times, want exactly 1 after a pull that changed settings", applied)
	}
	if v, ok, _ := sb.SettingGet("app.language"); !ok || v != "fr" {
		t.Fatalf("dev-b language = %q (%v), want fr", v, ok)
	}
	// Nothing new on the server: the pull short-circuits and stays silent.
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("callback fired %d times after a cycle that changed nothing, want 1", applied)
	}
}

// TestFingerprintNeverSyncs: e2e_key_fingerprint is derived from the e2e key,
// which never leaves this device. It must travel neither way — uploaded
// snapshots must not carry it, and a peer's snapshot carrying it must not
// overwrite the local value (the settings page would then show a fingerprint
// for a key this device does not have).
func TestFingerprintNeverSyncs(t *testing.T) {
	f := newFakeDAV(t)
	e, s := testEngine(t, f, "dev-a")
	for key, value := range map[string]string{
		"e2e_key_fingerprint": "AAAA-BBBB-CCCC",
		"app.language":        "en",
	} {
		if err := s.SettingSet(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	var snap SettingsSnapshot
	if err := json.Unmarshal(f.files["xclip-sync/settings/dev-a.json"], &snap); err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Settings["e2e_key_fingerprint"]; ok {
		t.Fatal("the e2e key fingerprint was uploaded")
	}
	if snap.Settings["app.language"] != "en" {
		t.Fatalf("behaviour key missing: %+v", snap.Settings)
	}

	// Download side: an older peer's snapshot that still carries the key.
	e2, s2 := testEngine(t, f, "dev-b")
	if err := s2.SettingSet("e2e_key_fingerprint", "LOCAL-ONLY"); err != nil {
		t.Fatal(err)
	}
	future := e2.cfg.NowFunc() + 10_000
	changed := e2.applySettingsSnapshot(SettingsSnapshot{
		DeviceID: "dev-a", UpdatedAt: future,
		Settings: map[string]string{
			"e2e_key_fingerprint": "PEER-VALUE",
			"app.theme":           "dark",
		},
		KeyUpdatedAt: map[string]int64{
			"e2e_key_fingerprint": future,
			"app.theme":           future,
		},
	})
	if changed != 1 {
		t.Fatalf("applied = %d, want 1 (only the behaviour key)", changed)
	}
	if v, _, _ := s2.SettingGet("e2e_key_fingerprint"); v != "LOCAL-ONLY" {
		t.Fatalf("local fingerprint overwritten by the peer: %q", v)
	}
	if v, ok, _ := s2.SettingGet("app.theme"); !ok || v != "dark" {
		t.Fatalf("behaviour key not applied: %q (%v)", v, ok)
	}
}
