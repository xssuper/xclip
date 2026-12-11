package uiapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xclip/internal/clipops"
	"xclip/internal/clipwatch"
	"xclip/internal/e2e"
	"xclip/internal/mqttsvc"
	"xclip/internal/platwin"
	"xclip/internal/store"
	"xclip/internal/syncsvc"
)

// e2e3 is the P3 acceptance: the whole network stack over one in-memory
// WebDAV — two devices syncing, an MQTT notice waking the peer, the E2E key
// sealing everything, and the recovery detector firing the reconnect.

// davFake is the in-memory WebDAV the acceptance tests sync against.
type davFake struct {
	files map[string][]byte
	colls map[string]bool
	srv   *httptest.Server
}

func newDAV(t *testing.T) *davFake {
	f := &davFake{files: map[string][]byte{}, colls: map[string]bool{"": true}}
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

func newTestEngine(t *testing.T, f *davFake, deviceID string, keys *e2e.Keys) *syncsvc.Engine {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	clock := &e2eClock{now: 1_700_000_000_000}
	return syncsvc.NewEngine(syncsvc.Config{
		DeviceID: deviceID, Enabled: true,
		URL: f.srv.URL, BasePath: "xclip-sync",
		E2E: keys, Store: s, DataDir: t.TempDir(), Secrets: s,
		NowFunc: clock.Now,
	})
}

type e2eClock struct{ now int64 }

func (c *e2eClock) Now() int64 { c.now++; return c.now }

func seedVia(t *testing.T, engine *syncsvc.Engine, s *store.Store, content string, ts int64) {
	t.Helper()
	// The sync cursor is the wall clock (now ms) and fetchSyncable filters
	// entries by sort_at >= cursor — production stamps entries with the same
	// clock, so the test does too (ts stays for the ordering assertions).
	nowMS := int64(1_700_000_000_000) + ts
	_, err := s.Insert(&store.Entry{
		ContentType: "text", Content: content, Preview: content,
		SourceApp: "notepad.exe", Timestamp: nowMS, CreatedAt: nowMS, SortAt: nowMS,
		ContentHash: syncsvc.ComputeSyncContentHash("text", content),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestE2ESyncTwoDevices(t *testing.T) {
	f := newDAV(t)
	ea := newTestEngine(t, f, "dev-a", nil)
	sa := ea.StoreForTest()
	seedVia(t, ea, sa, "from a one", 1000)
	seedVia(t, ea, sa, "from a two", 2000)
	st, err := ea.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "idle" || st.Uploaded < 2 {
		t.Fatalf("device A cycle = %+v", st)
	}
	// The server holds the head, the ops batch and the collections.
	if _, ok := f.files["xclip-sync/head.json"]; !ok {
		t.Fatal("head.json missing")
	}
	// The ops batches were pushed and then compacted into the snapshot
	// (XClip's cleanup_local_webdav_ops ordering): the snapshot carries
	// the items.
	snapData, ok := f.files["xclip-sync/devices/dev-a.json"]
	if !ok {
		t.Fatalf("snapshot missing: %v", fileKeys(f.files))
	}
	if len(snapData) == 0 {
		t.Fatal("snapshot empty")
	}
	// Device B pulls both.
	eb := newTestEngine(t, f, "dev-b", nil)
	sb := eb.StoreForTest()
	stB, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if stB.Received != 2 {
		t.Fatalf("device B received %d, want 2", stB.Received)
	}
	entries, _, err := sb.List(store.ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Content] = true
	}
	if !got["from a one"] || !got["from a two"] {
		t.Fatalf("device B entries = %v", entries)
	}
	// And B's own entry travels back to A. B's first cycle already ran
	// (it pulled A's two), so B pushes its delta on the NEXT cycle; A then
	// pulls it. The clock advances per Now() call, so the stamp is fresh.
	seedVia(t, eb, sb, "from b", 3000)
	if _, err := eb.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	stA2, err := ea.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("A's second cycle: %+v", stA2)
	entriesA, _, _ := sa.List(store.ListFilter{Limit: 10})
	var sawB bool
	for _, e := range entriesA {
		if e.Content == "from b" {
			sawB = true
		}
	}
	if !sawB {
		t.Fatal("device A never received B's entry")
	}
}

func TestE2EMqttInstantSync(t *testing.T) {
	f := newDAV(t)
	ea := newTestEngine(t, f, "dev-a", nil)
	sa := ea.StoreForTest()
	seedVia(t, ea, sa, "instant", 1000)
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// Device B with a handler whose notice sink wakes the engine — the
	// notice path of the wiring, without the broker in the middle.
	eb := newTestEngine(t, f, "dev-b", nil)
	var woke int
	handler := mqttsvc.NewHandler(mqttsvc.HandlerConfig{
		OwnDevice: "dev-b", OwnTopic: "xclip/xclip_x",
		NoticeSink: func() { woke++; eb.RequestSync() },
	})
	handler.SetScope(mustScope(t, f.srv.URL, "", "xclip-sync"))
	notice, err := mqttsvc.EncodeNotice(mustScope(t, f.srv.URL, "", "xclip-sync"), "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	handler.Message(mqttsvc.NotificationTopic("xclip/xclip_x"), notice, false)
	if woke != 1 {
		t.Fatalf("wake = %d", woke)
	}
	// The woken engine pulls without waiting for any interval.
	st, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Received != 1 {
		t.Fatalf("received = %d, want 1", st.Received)
	}
	// An echo (B's own device id) does not wake again.
	own, _ := mqttsvc.EncodeNotice(mustScope(t, f.srv.URL, "", "xclip-sync"), "dev-b")
	handler.Message(mqttsvc.NotificationTopic("xclip/xclip_x"), own, false)
	if woke != 1 {
		t.Fatalf("echo woke = %d", woke)
	}
}

func mustScope(t *testing.T, url, user, base string) string {
	scope, ok := mqttsvc.WebDAVScope(url, user, base)
	if !ok {
		t.Fatal("no scope")
	}
	return scope
}

func TestE2EEncryptedSync(t *testing.T) {
	f := newDAV(t)
	keys, ok := e2e.Parse("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8")
	if !ok {
		t.Fatal("vector key")
	}
	ea := newTestEngine(t, f, "dev-a", keys)
	sa := ea.StoreForTest()
	seedVia(t, ea, sa, "sealed world", 1000)
	if _, err := ea.SyncOnce(false); err != nil {
		t.Fatal(err)
	}
	// Every file except head.json is a TZE1 box.
	for name, data := range f.files {
		if name == "xclip-sync/head.json" {
			continue
		}
		if !strings.HasPrefix(string(data), "TZE1") {
			t.Fatalf("%s is plaintext with a key set", name)
		}
	}
	// B with the same key reads everything.
	eb := newTestEngine(t, f, "dev-b", keys)
	sb := eb.StoreForTest()
	st, err := eb.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Received != 1 {
		t.Fatalf("keyed peer received %d", st.Received)
	}
	entries, _, _ := sb.List(store.ListFilter{Limit: 10})
	if len(entries) != 1 || entries[0].Content != "sealed world" {
		t.Fatalf("keyed peer entries = %+v", entries)
	}
	// C without the key skips everything (and says so).
	ec := newTestEngine(t, f, "dev-c", nil)
	sc := ec.StoreForTest()
	stC, err := ec.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if stC.Received != 0 || stC.Skipped == 0 {
		t.Fatalf("keyless peer = %+v", stC)
	}
	entriesC, _, _ := sc.List(store.ListFilter{Limit: 10})
	if len(entriesC) != 0 {
		t.Fatalf("keyless peer stored %+v", entriesC)
	}
}

func TestE2ERecoveryWake(t *testing.T) {
	f := newDAV(t)
	engine := newTestEngine(t, f, "dev-a", nil)
	// An App wired with the engine: the recovery path must reach it.
	a := &App{Sync: engine, Store: engine.StoreForTest()}
	route := "10.0.0.1"
	a.recovery = &RecoveryDetector{
		now:   time.Now,
		wall:  time.Now,
		route: func() string { return route },
	}
	// First observation primes the detector; a route change fires.
	a.recovery.Observe(false)
	route = "10.0.0.2"
	now := time.Now().Add(30 * time.Second)
	a.recovery.now = func() time.Time { return now }
	a.recovery.wall = func() time.Time { return now }
	if !a.recovery.Observe(false) {
		t.Fatal("route change did not fire the recovery")
	}
	// runRecovery queues the engine's sync (no MQTT client in this test).
	a.runRecovery()
	if !engine.WakePending() {
		t.Fatal("recovery did not queue a sync")
	}
}

func fileKeys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The capture path still works with the network stack present (the e2eApp
// boot wires it): a captured entry syncs on the next cycle.
func TestE2ECaptureThenSync(t *testing.T) {
	f := newDAV(t)
	dir := t.TempDir()
	s, err := store.Open(dir + "/xclip.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fake := platwin.NewFake()
	fake.SourceOK = true
	p := fake.Platform()
	a := &App{Store: s, DataDir: dir}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	a.Plat = p
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	// Capture through the app's own watcher path.
	before := len(a.main.Entries)
	a.Watcher.SetClipboard(func() clipwatch.ClipState {
		return clipwatch.ClipState{Kind: clipwatch.ClipText, Text: "capture then sync"}
	})
	a.Watcher.Trigger()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(a.main.Entries) == before {
		time.Sleep(10 * time.Millisecond)
	}
	a.main.Refresh()
	if len(a.main.Entries) != 1 {
		t.Fatalf("entries = %d", len(a.main.Entries))
	}
	// Point the app's engine at the fake and sync.
	clock := &e2eClock{now: 1_700_000_000_000}
	a.Sync = syncsvc.NewEngine(syncsvc.Config{
		DeviceID: "dev-app", Enabled: true, URL: f.srv.URL, BasePath: "xclip-sync",
		Store: s, DataDir: dir, Secrets: s, NowFunc: clock.Now,
	})
	st, err := a.Sync.SyncOnce(false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Uploaded < 1 {
		t.Fatalf("upload = %+v", st)
	}
	// The captured entry reached the server (the ops batch, then
	// compacted into the snapshot by the same cycle — XClip's
	// cleanup ordering).
	if _, ok := f.files["xclip-sync/devices/dev-app.json"]; !ok {
		t.Fatalf("captured entry never reached the server: %v", fileKeys(f.files))
	}
}

var _ = json.Marshal
