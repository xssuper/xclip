package webdav

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeServer is an in-memory WebDAV: files map, collections set, and the
// methods the sync uses. It records the last request for auth assertions.
type fakeServer struct {
	files     map[string][]byte
	colls     map[string]bool
	lastAuth  string
	lastUser  string
	lastPass  string
	lastDepth string
	srv       *httptest.Server
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{files: map[string][]byte{}, colls: map[string]bool{"": true}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.lastUser, f.lastPass, _ = r.BasicAuth()
		f.lastAuth = r.Header.Get("Authorization")
		path := strings.TrimPrefix(r.URL.Path, "/")
		f.lastDepth = r.Header.Get("Depth")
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
			depth := r.Header.Get("Depth")
			prefix := path + "/"
			var sb strings.Builder
			sb.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
			// The collection itself.
			sb.WriteString(`<d:response><d:href>` + path + `/</d:href></d:response>`)
			for name := range f.files {
				if strings.HasPrefix(name, prefix) {
					child := strings.TrimPrefix(name, prefix)
					if child != "" && !strings.Contains(child, "/") {
						sb.WriteString(`<d:response><d:href>` + name + `</d:href></d:response>`)
					}
				}
			}
			for name := range f.colls {
				if name != "" && strings.HasPrefix(name, prefix) {
					sb.WriteString(`<d:response><d:href>` + name + `/</d:href></d:response>`)
				}
			}
			sb.WriteString(`</d:multistatus>`)
			if depth == "0" && path != "" {
				if _, ok := f.files[path]; !ok {
					if !f.colls[path] {
						w.WriteHeader(http.StatusNotFound)
						return
					}
				}
			}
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

func TestAuthHeader(t *testing.T) {
	f := newFakeServer(t)
	c := NewClient(f.srv.URL, "alice", "s3cret", "xclip-sync")
	if _, err := c.Get("head.json"); err == nil {
		t.Fatal("GET on a missing file should error")
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cret"))
	if f.lastAuth != want {
		t.Fatalf("auth header = %q, want %q", f.lastAuth, want)
	}
}

func TestEnsureCollectionsIdempotent(t *testing.T) {
	f := newFakeServer(t)
	c := NewClient(f.srv.URL, "", "", "base")
	if err := c.EnsureCollections("devices", "ops"); err != nil {
		t.Fatal(err)
	}
	if !f.colls["base/devices"] || !f.colls["base/ops"] {
		t.Fatalf("collections = %v", f.colls)
	}
	// Again: the fake returns 201 for every MKCOL, which is still fine.
	if err := c.EnsureCollections("devices"); err != nil {
		t.Fatalf("second MKCOL: %v", err)
	}
}

func TestEnsureCollectionsCreatesBasePath(t *testing.T) {
	f := newFakeServer(t)
	c := NewClient(f.srv.URL, "", "", "base/sub")
	if err := c.EnsureCollections("devices", "ops"); err != nil {
		t.Fatal(err)
	}
	// The base path is created segment by segment FROM THE SERVER ROOT, then
	// the relative collections under it.
	for _, want := range []string{"base", "base/sub", "base/sub/devices", "base/sub/ops"} {
		if !f.colls[want] {
			t.Fatalf("collection %q missing: %v", want, f.colls)
		}
	}
}

func TestMKCOLDistinguishesFileFromCollection(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "MKCOL":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "PROPFIND":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			io.WriteString(w, body)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "", "")
	const file = `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response>` +
		`<d:href>/devices</d:href><d:propstat><d:prop><d:resourcetype/>` +
		`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`
	collection := strings.Replace(file, "<d:resourcetype/>",
		"<d:resourcetype><d:collection/></d:resourcetype>", 1)
	// A FILE where the collection should be: the 405 is not "already there".
	body = file
	if err := c.EnsureCollections("devices"); err == nil {
		t.Fatal("a file in place of the collection was accepted")
	}
	body = collection
	if err := c.EnsureCollections("devices"); err != nil {
		t.Fatalf("collection rejected: %v", err)
	}
	// A server that reports no resourcetype at all is inconclusive, not a failure.
	body = `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response>` +
		`<d:href>/devices/</d:href></d:response></d:multistatus>`
	if err := c.EnsureCollections("devices"); err != nil {
		t.Fatalf("inconclusive PROPFIND body rejected: %v", err)
	}
}

func TestPutRejectsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			w.WriteHeader(http.StatusCreated)
			return
		}
		http.Redirect(w, r, "/target", http.StatusFound)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "", "")
	// Following the 302 turns the PUT into a bodyless GET and the target's 201
	// reads as "uploaded" — the snapshot never reached the sync folder.
	if err := c.Put("head.json", []byte(`{}`)); err == nil {
		t.Fatal("a 302 was treated as a successful upload")
	}
}

func TestCloseCancelsCooldown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "", "")
	done := make(chan error, 1)
	go func() {
		_, err := c.Do("GET", "head.json", nil, "")
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	c.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the rate-limit cooldown survived Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not cancel the cooldown")
	}
}

func TestGetPutRoundTrip(t *testing.T) {
	f := newFakeServer(t)
	c := NewClient(f.srv.URL, "", "", "")
	if err := c.Put("head.json", []byte(`{"updated_at":5}`)); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get("head.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"updated_at":5}` {
		t.Fatalf("round trip = %q", got)
	}
	// Delete then Get: 404.
	if err := c.Delete("head.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get("head.json"); err == nil {
		t.Fatal("GET after DELETE should 404")
	}
	// Delete a missing resource: not an error.
	if err := c.Delete("head.json"); err != nil {
		t.Fatalf("DELETE missing: %v", err)
	}
}

func TestListDevicesParsesHref(t *testing.T) {
	f := newFakeServer(t)
	f.files["devices/dev-a.json"] = []byte("{}")
	f.files["devices/dev-b.json"] = []byte("{}")
	f.colls["devices"] = true
	c := NewClient(f.srv.URL, "", "", "")
	names, err := c.ListDevices("devices")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 {
		t.Fatalf("names = %v, want two devices", names)
	}
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	if !seen["dev-a.json"] || !seen["dev-b.json"] {
		t.Fatalf("names = %v", names)
	}
}

func TestParseHeadCorruptIsFalse(t *testing.T) {
	if _, ok := ParseHead([]byte(`{{{`)); ok {
		t.Fatal("corrupt head parsed")
	}
	h, ok := ParseHead([]byte(``))
	if !ok || h == nil || len(h.Devices) != 0 {
		t.Fatalf("empty head = %+v, %v", h, ok)
	}
	h, ok = ParseHead([]byte(`{"updated_at":9,"devices":{"d1":{"latest_op_seq":3}}}`))
	if !ok || h.UpdatedAt != 9 || h.Devices["d1"].LatestOpSeq != 3 {
		t.Fatalf("head = %+v", h)
	}
	// A devices-less head still parses (serde defaults).
	h, ok = ParseHead([]byte(`{"updated_at":1}`))
	if !ok || h.Devices == nil {
		t.Fatalf("devices-less head = %+v", h)
	}
}

func TestMergeHeadTakesMax(t *testing.T) {
	base := &SyncHead{UpdatedAt: 10, Devices: map[string]*DeviceHead{
		"d1": {LatestOpSeq: 5, SnapshotUpdatedAt: 100},
		"d2": {LatestOpSeq: 7},
	}}
	in := &SyncHead{UpdatedAt: 4, Devices: map[string]*DeviceHead{
		"d1": {LatestOpSeq: 3, SnapshotUpdatedAt: 200, SettingsUpdatedAt: 9},
		"d3": {LatestOpSeq: 1},
	}}
	base.Merge(in)
	if base.UpdatedAt != 10 {
		t.Fatalf("updated_at = %d, want max 10", base.UpdatedAt)
	}
	if base.Devices["d1"].LatestOpSeq != 5 || base.Devices["d1"].SnapshotUpdatedAt != 200 || base.Devices["d1"].SettingsUpdatedAt != 9 {
		t.Fatalf("d1 = %+v", base.Devices["d1"])
	}
	if base.Devices["d3"] == nil || base.Devices["d3"].LatestOpSeq != 1 {
		t.Fatal("d3 missing")
	}
	if base.Devices["d2"].LatestOpSeq != 7 {
		t.Fatal("d2 lost")
	}
}

func TestOpsFilename(t *testing.T) {
	if got := OpsFilename("dev", 42); got != "dev__00000000000000000042.json" {
		t.Fatalf("ops filename = %q", got)
	}
	if got := OpsFilename("dev", -3); got != "dev__00000000000000000000.json" {
		t.Fatalf("negative seq = %q", got)
	}
}

func TestHeadMarshalRoundTrip(t *testing.T) {
	h := &SyncHead{UpdatedAt: 3, Devices: map[string]*DeviceHead{"d": {LatestOpSeq: 2}}}
	data, err := h.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, ok := ParseHead(data)
	if !ok || back.UpdatedAt != 3 || back.Devices["d"].LatestOpSeq != 2 {
		t.Fatalf("round trip = %+v", back)
	}
	// Every field is on the wire (serde has no skip).
	var probe map[string]any
	_ = json.Unmarshal(data, &probe)
	devs := probe["devices"].(map[string]any)["d"].(map[string]any)
	for _, k := range []string{"latest_op_seq", "snapshot_updated_at", "snapshot_op_seq", "settings_updated_at"} {
		if _, ok := devs[k]; !ok {
			t.Fatalf("device head missing %q on the wire: %s", k, data)
		}
	}
}

func TestExists(t *testing.T) {
	f := newFakeServer(t)
	c := NewClient(f.srv.URL, "", "", "")
	f.files["head.json"] = []byte("{}")
	ok, err := c.Exists("head.json")
	if err != nil || !ok {
		t.Fatalf("Exists(head.json) = %v, %v", ok, err)
	}
	ok, err = c.Exists("missing.json")
	if err != nil || ok {
		t.Fatalf("Exists(missing) = %v, %v", ok, err)
	}
	// The Depth header reaches the server (the fake records it).
	if f.lastDepth != "0" {
		t.Fatalf("Depth header = %q, want 0", f.lastDepth)
	}
}
