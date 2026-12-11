package clipwatch

import (
	"testing"
	"time"

	"xclip/internal/clipops"
	"xclip/internal/platwin"
	"xclip/internal/store"
)

func newWatcher(t *testing.T) (*Watcher, *platwin.Fake, *clipops.Pipeline, chan captured) {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	p := &clipops.Pipeline{Store: s, DataDir: t.TempDir(), Dedup: true, Persistent: true}
	fake := platwin.NewFake()
	fake.SourceName = "notepad.exe"
	fake.SourcePath = `C:\Windows\notepad.exe`
	fake.SourceOK = true
	out := make(chan captured, 16)
	w := New(p, fake.Platform(), func(e store.Entry, merged bool) {
		out <- captured{e, merged}
	})
	return w, fake, p, out
}

type captured struct {
	entry  store.Entry
	merged bool
}

func TestCaptureTextOnTrigger(t *testing.T) {
	w, _, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	w.SetClipboard(func() ClipState {
		return ClipState{Kind: ClipText, Text: "hello from clipboard"}
	})
	w.Trigger()
	got := waitCapture(t, out)
	if got.entry.Content != "hello from clipboard" {
		t.Fatalf("content = %q", got.entry.Content)
	}
	if got.entry.SourceApp != "notepad.exe" {
		t.Fatalf("source app = %q, want notepad.exe", got.entry.SourceApp)
	}
	if got.merged {
		t.Fatal("first capture merged")
	}
}

func TestCaptureImagePriority(t *testing.T) {
	w, _, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	png := []byte("\x89PNG\r\n\x1a\nclip-image")
	w.SetClipboard(func() ClipState {
		return ClipState{Kind: ClipImage, ImageBytes: png, Text: "also text"}
	})
	w.Trigger()
	got := waitCapture(t, out)
	if got.entry.ContentType != "image" {
		t.Fatalf("type = %q, want image (image beats text)", got.entry.ContentType)
	}
}

func TestCaptureFilesBeatsImage(t *testing.T) {
	w, _, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	w.SetClipboard(func() ClipState {
		return ClipState{Kind: ClipFiles, Files: []string{`C:\a.png`}, ImageBytes: []byte("\x89PNG\r\n\x1a\nx")}
	})
	w.Trigger()
	got := waitCapture(t, out)
	if got.entry.ContentType != "image" {
		t.Fatalf("type = %q (single .png file → image)", got.entry.ContentType)
	}
}

func TestSourceAppFromFake(t *testing.T) {
	w, fake, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	fake.SourceOK = false
	w.SetClipboard(func() ClipState { return ClipState{Kind: ClipText, Text: "x"} })
	w.Trigger()
	got := waitCapture(t, out)
	if got.entry.SourceApp != "" {
		t.Fatalf("source app = %q, want empty when foreground unresolvable", got.entry.SourceApp)
	}
}

func TestDedupAcrossTriggers(t *testing.T) {
	w, _, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	w.SetClipboard(func() ClipState { return ClipState{Kind: ClipText, Text: "same content"} })
	w.Trigger()
	first := waitCapture(t, out)
	if first.merged {
		t.Fatal("first trigger merged")
	}
	w.Trigger() // same clipboard state again
	second := waitCapture(t, out)
	if !second.merged {
		t.Fatal("second trigger did not merge")
	}
	if second.entry.ID != first.entry.ID {
		t.Fatalf("merged into different ids: %d vs %d", second.entry.ID, first.entry.ID)
	}
}

func TestStopIdempotent(t *testing.T) {
	w, _, _, _ := newWatcher(t)
	w.Start()
	w.Stop()
	w.Stop() // no panic
	w.Trigger()
}

func TestOwnWriteSuppressed(t *testing.T) {
	w, _, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	w.SetClipboard(func() ClipState { return ClipState{Kind: ClipText, Text: "mine"} })
	w.MarkOwnWrite()
	w.Trigger()
	select {
	case got := <-out:
		t.Fatalf("own write captured: %q", got.entry.Content)
	case <-time.After(150 * time.Millisecond):
	}
	// A later non-own change still captures.
	w.SetClipboard(func() ClipState { return ClipState{Kind: ClipText, Text: "theirs"} })
	w.Trigger()
	got := waitCapture(t, out)
	if got.entry.Content != "theirs" {
		t.Fatalf("content = %q", got.entry.Content)
	}
}

func TestSequenceDedup(t *testing.T) {
	w, _, _, out := newWatcher(t)
	w.Start()
	defer w.Stop()
	seq := int64(100)
	w.SetSequence(func() int64 { return seq })
	w.SetClipboard(func() ClipState { return ClipState{Kind: ClipText, Text: "v1"} })
	w.Trigger()
	waitCapture(t, out)
	// Same sequence again (event queued while busy): no second capture.
	w.Trigger()
	select {
	case got := <-out:
		t.Fatalf("duplicate sequence captured: %q", got.entry.Content)
	case <-time.After(150 * time.Millisecond):
	}
	seq = 101
	w.SetClipboard(func() ClipState { return ClipState{Kind: ClipText, Text: "v2"} })
	w.Trigger()
	got := waitCapture(t, out)
	if got.entry.Content != "v2" {
		t.Fatalf("content = %q", got.entry.Content)
	}
}

func waitCapture(t *testing.T, out chan captured) captured {
	t.Helper()
	select {
	case got := <-out:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("no capture within 2s")
		return captured{}
	}
}
