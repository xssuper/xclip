package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImageExtensionFromMagic(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"gif", []byte("GIF89a\x00\x00"), "gif"},
		{"png", []byte("\x89PNG\r\n\x1a\n\x00\x00"), "png"},
		{"jpg", []byte("\xFF\xD8\xFF\xE0"), "jpg"},
		{"webp", append(append([]byte("RIFF"), 0, 0, 0, 0), []byte("WEBP")...), "webp"},
		{"bmp", []byte("BM6\x00"), "bmp"},
		{"unknown", []byte("hello"), ""},
		{"empty", nil, ""},
	}
	for _, c := range cases {
		if got := ImageExtensionFromMagic(c.data); got != c.want {
			t.Errorf("%s: ImageExtensionFromMagic = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestWriteAttachmentContentAddressed(t *testing.T) {
	dir := t.TempDir()
	data := []byte("\x89PNG\r\n\x1a\nxclip-pixel-data")
	first, err := WriteAttachment(dir, data, "png")
	if err != nil {
		t.Fatal(err)
	}
	second, err := WriteAttachment(dir, data, "png")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("same bytes wrote two paths: %s vs %s", first, second)
	}
	base := filepath.Base(first)
	if len(base) < 8 || base[:4] != "img_" {
		t.Fatalf("attachment name %q does not start with img_", base)
	}
	info, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(data)) {
		t.Fatalf("attachment size = %d, want %d", info.Size(), len(data))
	}
	// Different bytes, different name.
	other, err := WriteAttachment(dir, append(append([]byte{}, data...), 'x'), "png")
	if err != nil {
		t.Fatal(err)
	}
	if other == first {
		t.Fatal("different bytes reused the same attachment")
	}
}

func TestWriteAttachmentRewritesCorrupt(t *testing.T) {
	dir := t.TempDir()
	data := []byte("\x89PNG\r\n\x1a\nfull-payload")
	path, err := WriteAttachment(dir, data, "png")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash-truncated file: same name, wrong size.
	if err := os.WriteFile(path, data[:5], 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := WriteAttachment(dir, data, "png")
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("rewrite went to a different path: %s vs %s", got, path)
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(data)) {
		t.Fatalf("corrupt attachment not rewritten: size = %d", info.Size())
	}
}

func TestSweepSessionRemovesUnreferenced(t *testing.T) {
	dataDir := t.TempDir()
	attDir := SessionAttachmentsRoot(dataDir)
	kept, err := WriteAttachment(attDir, []byte("kept-bytes"), "png")
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := WriteAttachment(attDir, []byte("orphan-bytes"), "png")
	if err != nil {
		t.Fatal(err)
	}
	keptName := filepath.Base(kept)
	removed, err := SweepSessionAttachments(dataDir, []string{`C:\somewhere\` + keptName})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("referenced attachment deleted: %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan attachment survived: %v", err)
	}
	// Sweeping a missing directory is not an error.
	n, err := SweepSessionAttachments(filepath.Join(dataDir, "nope"), nil)
	if err != nil || n != 0 {
		t.Fatalf("missing dir sweep: n=%d err=%v", n, err)
	}
}

func TestClearSessionRoot(t *testing.T) {
	dataDir := t.TempDir()
	attDir := SessionAttachmentsRoot(dataDir)
	if _, err := WriteAttachment(attDir, []byte("x"), "png"); err != nil {
		t.Fatal(err)
	}
	if err := ClearSessionRoot(dataDir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(SessionRoot(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("session root not empty: %v", entries)
	}
}
