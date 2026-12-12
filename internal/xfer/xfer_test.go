package xfer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xclip/internal/store"
)

func TestSealUnsealRoundTrip(t *testing.T) {
	plain := []byte(`{"hello":"world","n":42}`)
	sealed, err := Seal(plain, "a-long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Unseal(sealed, "a-long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %q", got)
	}
	// Wrong password.
	if _, err := Unseal(sealed, "another-long-enough-pass"); err == nil {
		t.Fatal("wrong password unsealed")
	}
	// Tampered byte.
	bad := append([]byte{}, sealed...)
	bad[len(bad)-1] ^= 0xFF
	if _, err := Unseal(bad, "a-long-enough-password"); err == nil {
		t.Fatal("tampered archive unsealed")
	}
	// Too short.
	if _, err := Unseal(sealed[:20], "a-long-enough-password"); err == nil {
		t.Fatal("short archive unsealed")
	}
	// Bad magic.
	badMagic := append([]byte("XCLIPFR\x02"), sealed[8:]...)
	if _, err := Unseal(badMagic, "a-long-enough-password"); err == nil {
		t.Fatal("bad magic unsealed")
	}
}

func TestSealHeaderShape(t *testing.T) {
	sealed, err := Seal([]byte("x"), "a-long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) < HeaderLen+16 {
		t.Fatalf("sealed len %d < %d", len(sealed), HeaderLen+16)
	}
	if string(sealed[:8]) != Magic {
		t.Fatalf("magic = %q", sealed[:8])
	}
	// The nonce occupies [24:36]; a second seal of the same plaintext must
	// differ there (a fresh random nonce), proving it is not a constant.
	sealed2, err := Seal([]byte("x"), "a-long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(sealed[24:36], sealed2[24:36]) {
		t.Fatal("nonce repeated across seals")
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src, err := store.Open(filepath.Join(dir, "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	seed := func(ct, content string, external bool) {
		if _, err := src.Insert(&store.Entry{
			ContentType: ct, Content: content, Preview: content,
			SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1,
			IsExternal: external,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed("text", "one", false)
	seed("code", "two", false)
	seed("url", "https://x", false)
	seed("image", "img.png", false) // excluded
	seed("file", "C:\\f.txt", true) // external → excluded

	path := filepath.Join(dir, "out.xclipfr")
	rep, err := Export(src, path, "transfer-password-1234")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Transferred != 3 || rep.Excluded != 2 {
		t.Fatalf("export report = %+v, want 3/2", rep)
	}

	dst, err := store.Open(filepath.Join(dir, "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	// An import stores plaintext, so it refuses to run unacknowledged.
	if _, err := ImportXfer(dst, path, "transfer-password-1234", false); err == nil {
		t.Fatal("import ran without the plaintext acknowledgement")
	}
	rep2, err := ImportXfer(dst, path, "transfer-password-1234", true)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Transferred != 3 || !rep2.Import {
		t.Fatalf("import report = %+v, want 3 transferred", rep2)
	}
	entries, _, err := dst.List(store.ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Content] = true
		// The hash is what the capture pipeline dedups on: a row without one
		// lets the same text land a second time.
		if e.ContentHash != store.CalcTextHash(e.Content) {
			t.Fatalf("imported %q has content hash %d", e.Content, e.ContentHash)
		}
	}
	for _, want := range []string{"one", "two", "https://x"} {
		if !got[want] {
			t.Fatalf("entry %q did not travel", want)
		}
	}
	if got["img.png"] || got["C:\\f.txt"] {
		t.Fatal("an excluded entry travelled")
	}
	// Re-importing the same archive inserts nothing and skips every row.
	rep3, err := ImportXfer(dst, path, "transfer-password-1234", true)
	if err != nil {
		t.Fatal(err)
	}
	if rep3.Transferred != 0 || rep3.Excluded != 3 {
		t.Fatalf("second import = %+v, want 0 transferred / 3 excluded", rep3)
	}
}

func TestPasswordBounds(t *testing.T) {
	if _, err := Seal([]byte("x"), strings.Repeat("a", 11)); err == nil {
		t.Fatal("11-char password sealed")
	}
	if _, err := Seal([]byte("x"), strings.Repeat("a", 1025)); err == nil {
		t.Fatal("1025-char password sealed")
	}
	if _, err := Seal([]byte("x"), strings.Repeat("a", 12)); err != nil {
		t.Fatalf("12-char password rejected: %v", err)
	}
}

func TestExportFileExists(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "xclip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(&store.Entry{ContentType: "text", Content: "x", Preview: "x", SourceApp: "t", Timestamp: 1, CreatedAt: 1, SortAt: 1}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "a.xclipfr")
	if _, err := Export(s, path, "pw-password-12345"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("export file missing: %v", err)
	}
}
