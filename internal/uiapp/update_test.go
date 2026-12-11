package uiapp

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/update"
)

func TestUpdateClientConfig(t *testing.T) {
	a := &App{}
	a.version = "v0.1.0"
	c := a.updateClient()
	if c == nil {
		t.Fatal("nil client")
	}
	// The client's Current must be the app's version; App/Channel are pinned.
	// (update.Client does not export them, so assert through a Check against a
	// feed that names this app/channel — a mismatch errors.)
	srv := feedServer(t, feedDoc{
		Schema:  update.SchemaVersion,
		App:     "name.xclip.xclip",
		Channel: "stable",
		Latest:  update.Release{Version: "v0.2.0", Assets: []update.Asset{{OS: "windows", Arch: "amd64", Format: update.FormatNSIS, URL: "https://example.com/a.nsis", Size: 1, SHA256: strings.Repeat("a", 64)}}},
	})
	defer srv.Close()
	a.testFeedHTTP = srv.Client()
	a.testPublicKey = signPub
	c2 := a.updateClientWith(srv.URL + "/latest.json")
	feed, err := c2.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if feed.Latest.Version != "v0.2.0" {
		t.Fatalf("feed version = %q", feed.Latest.Version)
	}
}

func TestCheckForUpdateNoFeed(t *testing.T) {
	// A feed whose latest is NOT newer than the running version → Check
	// returns (nil, nil): no notification.
	a := &App{}
	a.version = "v0.2.0"
	srv := feedServer(t, feedDoc{
		Schema: update.SchemaVersion, App: "name.xclip.xclip", Channel: "stable",
		Latest: update.Release{Version: "v0.1.0", Assets: []update.Asset{{OS: "windows", Arch: "amd64", Format: update.FormatNSIS, URL: "https://example.com/a.nsis", Size: 1, SHA256: strings.Repeat("a", 64)}}},
	})
	defer srv.Close()
	a.testFeedHTTP = srv.Client()
	a.testPublicKey = signPub
	c := a.updateClientWith(srv.URL + "/latest.json")
	feed, err := c.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if feed != nil {
		t.Fatalf("feed = %+v, want nil (not newer)", feed)
	}
}

func TestCheckForUpdateNewer(t *testing.T) {
	a := &App{}
	a.version = "v0.1.0"
	var notified []string
	a.notifyFn = func(title, body string) { notified = append(notified, body) }
	srv := feedServer(t, feedDoc{
		Schema: update.SchemaVersion, App: "name.xclip.xclip", Channel: "stable",
		Latest: update.Release{Version: "v0.2.0", Assets: []update.Asset{{OS: "windows", Arch: "amd64", Format: update.FormatNSIS, URL: "https://example.com/a.nsis", Size: 1, SHA256: strings.Repeat("a", 64)}}},
	})
	defer srv.Close()
	a.testFeedHTTP = srv.Client()
	a.testPublicKey = signPub
	c := a.updateClientWith(srv.URL + "/latest.json")
	feed, err := c.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if feed == nil {
		t.Fatal("feed nil for a newer version")
	}
	if feed.Latest.Version != "v0.2.0" {
		t.Fatalf("version = %q", feed.Latest.Version)
	}
}

func TestInstallManagedExternally(t *testing.T) {
	// A zip/portable install on Windows reports ErrManagedExternally (the
	// package manager owns it); the app falls back to a manual-download hint.
	a := &App{}
	a.version = "v0.1.0"
	// A ZIP (portable) install is managed by the package manager / manually:
	// installUpdate reports ErrManagedExternally without downloading.
	err := a.installUpdate(update.Asset{OS: "windows", Arch: "amd64", Format: update.FormatZIP, URL: "https://example.com/a.zip", Size: 1, SHA256: strings.Repeat("a", 64)}, "v0.2.0", func() {})
	if err == nil {
		t.Fatal("zip install succeeded, want ErrManagedExternally")
	}
	if !errors.Is(err, update.ErrManagedExternally) {
		t.Fatalf("err = %v, want ErrManagedExternally", err)
	}
}

// feedDoc is the signed-feed JSON the test server serves.
type feedDoc struct {
	Schema  int            `json:"schema"`
	App     string         `json:"app"`
	Channel string         `json:"channel,omitempty"`
	Latest  update.Release `json:"latest"`
}

// feedServer serves a latest.json (and a .sig the client accepts when the key
// is empty) at the given URL. key signs the body when non-empty.
func feedServer(t *testing.T, doc feedDoc) *httptest.Server {
	t.Helper()
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	sign := func(w http.ResponseWriter) {
		sig, err := update.Sign(body, signKey)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(sig))
	}
	// FeedURL is <server>/latest.json; the signature is fetched from
	// <server>/latest.json.sig. Register both plus a root fallback.
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	})
	mux.HandleFunc("/latest.json.sig", func(w http.ResponseWriter, r *http.Request) {
		sign(w)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	})
	return httptest.NewTLSServer(mux)
}

// signKey signs the test feed; signPub is its public half, injected as the
// client's key via a.testPublicKey (update.New requires a key and always
// verifies the signature).
var (
	signKey = ed25519.NewKeyFromSeed([]byte("xclip-test-feed-key-000000000000"))
	signPub = signKey.Public().(ed25519.PublicKey)
)

func TestFeedURLConstant(t *testing.T) {
	if feedURL == "" {
		t.Fatal("empty feedURL")
	}
	if _, err := os.Stat(filepath.Join("..", "..", "go.mod")); err != nil {
		t.Fatal("go.mod missing")
	}
	if fmt.Sprintf("%T", feedURL) != "string" {
		t.Fatal("feedURL not a string")
	}
}

func TestFeedPublicKeyParses(t *testing.T) {
	if _, err := update.ParsePublicKey(feedPublicKey); err != nil {
		t.Fatalf("feedPublicKey does not parse: %v", err)
	}
}
