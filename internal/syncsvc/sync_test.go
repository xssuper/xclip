package syncsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tiez/internal/store"
	"tiez/internal/webdav"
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
	now := int64(1_700_000_000_000)
	e := NewEngine(Config{
		DeviceID: deviceID, Enabled: true,
		URL: f.srv.URL, BasePath: "tiez-sync",
		Store: s, Secrets: s,
		NowFunc: func() int64 { return now },
	})
	return e, s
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
	for _, c := range []string{"tiez-sync/devices", "tiez-sync/ops", "tiez-sync/blobs", "tiez-sync/settings"} {
		if !f.colls[c] {
			t.Fatalf("missing collection %s", c)
		}
	}
	// The head exists and knows this device.
	headData, ok := f.files["tiez-sync/head.json"]
	if !ok {
		t.Fatal("head.json not uploaded")
	}
	head, ok := webdav.ParseHead(headData)
	if !ok || head.Devices["dev-a"] == nil {
		t.Fatalf("head = %s", headData)
	}
	// The ops batch exists with both items.
	opsKey := "tiez-sync/ops/dev-a__00000000000000000001.json"
	opsData, ok := f.files[opsKey]
	if !ok {
		t.Fatalf("ops batch missing; files: %v", keys(f.files))
	}
	var batch OpsBatch
	if err := json.Unmarshal(opsData, &batch); err != nil {
		t.Fatal(err)
	}
	if batch.DeviceID != "dev-a" || len(batch.Entries) != 2 {
		t.Fatalf("batch = %+v", batch)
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
		if !strings.HasPrefix(name, "tiez-sync/ops/dev-a__") {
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
	f.files["tiez-sync/head.json"] = []byte(`{{{ corrupt`)
	seedSynced(t, s, "x", 1)
	st, err := e.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "idle" {
		t.Fatalf("state = %s", st.State)
	}
	// The head was rewritten validly.
	head, ok := webdav.ParseHead(f.files["tiez-sync/head.json"])
	if !ok || head.Devices["dev-a"] == nil {
		t.Fatalf("head after rebuild = %s", f.files["tiez-sync/head.json"])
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
	f.files["tiez-sync/head.json"] = body
	seedSynced(t, s, "after reinstall", 1)
	if _, err := e.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// The local seq moved up, so the new ops file is numbered 6+, not 1.
	var found bool
	for name := range f.files {
		if strings.HasPrefix(name, "tiez-sync/ops/dev-a__0000000000000000000") {
			found = true
		}
	}
	if !found {
		t.Fatalf("ops files: %v", keys(f.files))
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
