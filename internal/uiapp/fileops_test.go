package uiapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xclip/internal/store"
)

func TestReadTextFilePreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("hello file\nsecond line"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, truncated, err := ReadTextFilePreview(path)
	if err != nil {
		t.Fatal(err)
	}
	if text != "hello file\nsecond line" || truncated {
		t.Fatalf("preview = %q truncated=%v", text, truncated)
	}
}

func TestReadTextFilePreviewTruncates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.txt")
	big := strings.Repeat("x", 150*1024) // 150 KB > 100 KB cap
	if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	text, truncated, err := ReadTextFilePreview(path)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Fatal("150KB file not truncated")
	}
	if len(text) > 100*1024+16 {
		t.Fatalf("truncated text too long: %d", len(text))
	}
}

func TestReadTextFilePreviewNonUTF8(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bin.txt")
	if err := os.WriteFile(path, []byte{0xFF, 0xFE, 0x00, 0x01}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadTextFilePreview(path); err == nil {
		t.Fatal("non-UTF8 succeeded")
	}
}

func TestReadTextFilePreviewMissing(t *testing.T) {
	if _, _, err := ReadTextFilePreview(filepath.Join(t.TempDir(), "nope.txt")); err == nil {
		t.Fatal("missing file succeeded")
	}
}

func TestOpenEntryDispatch(t *testing.T) {
	dir := t.TempDir()
	var opened []string
	a := &App{}
	a.OpenEntryWith = func(e store.Entry) error {
		opened = append(opened, e.Content)
		return nil
	}
	pdf := filepath.Join(dir, "doc.pdf")
	_ = os.WriteFile(pdf, []byte("x"), 0o644)
	png := filepath.Join(dir, "pic.png")
	_ = os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n"), 0o644)
	if err := a.OpenEntry(store.Entry{ContentType: "file", Content: pdf}); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenEntry(store.Entry{ContentType: "image", Content: png}); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenEntry(store.Entry{ContentType: "text", Content: "plain text"}); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 2 {
		t.Fatalf("opened = %v, want the file and image only", opened)
	}
}

func TestWatchEntryFileRefreshes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "watched.txt")
	if err := os.WriteFile(path, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	woken := make(chan struct{}, 4)
	a.WatchEntryFile(1, path, func() { woken <- struct{}{} })
	// An external write wakes the watch (the directory watch fires for the
	// file's parent directory).
	if err := os.WriteFile(path, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-woken:
	case <-time.After(3 * time.Second):
		t.Fatal("external write did not wake the watch")
	}
	a.UnwatchEntryFile(1)
	if _, ok := a.watches[1]; ok {
		t.Fatal("watch not removed")
	}
}
