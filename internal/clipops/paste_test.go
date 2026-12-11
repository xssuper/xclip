package clipops

import (
	"os"
	"path/filepath"
	"testing"

	"xclip/internal/platwin"
	"xclip/internal/store"
)

func pasteStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, t.TempDir()
}

func insertEntry(t *testing.T, s *store.Store, e store.Entry) store.Entry {
	t.Helper()
	if e.ContentType == "" {
		e.ContentType = "text"
	}
	if e.Preview == "" {
		e.Preview = e.Content
	}
	if e.SourceApp == "" {
		e.SourceApp = "test"
	}
	if e.Timestamp == 0 {
		e.Timestamp = 1000
		e.CreatedAt = 1000
		e.SortAt = 1000
	}
	id, err := s.Insert(&e)
	if err != nil {
		t.Fatal(err)
	}
	e.ID = id
	return e
}

// recorders captures what the writers received.
type recorders struct {
	text  []string
	html  [2]string
	image []byte
	files []string
}

func wireRecoders(r *recorders) {
	WireClipboard(
		func(s string) error { r.text = append(r.text, s); return nil },
		func(h, a string) error { r.html = [2]string{h, a}; return nil },
		func(b []byte) error { r.image = b; return nil },
		func(p []string) error { r.files = append(r.files, p...); return nil },
	)
}

func TestPasteTextWritesClipboard(t *testing.T) {
	s, _ := pasteStore(t)
	r := &recorders{}
	wireRecoders(r)
	e := insertEntry(t, s, store.Entry{ContentType: "text", Content: "paste me", Preview: "paste me"})
	fake := platwin.NewFake()
	if err := Paste(fake.Platform(), s, e, false, false); err != nil {
		t.Fatal(err)
	}
	if len(r.text) != 1 || r.text[0] != "paste me" {
		t.Fatalf("text writers = %v", r.text)
	}
	back, _ := s.Get(e.ID)
	if back.UseCount != 1 {
		t.Fatalf("use_count = %d", back.UseCount)
	}
}

func TestPasteRichWritesHTML(t *testing.T) {
	s, _ := pasteStore(t)
	r := &recorders{}
	wireRecoders(r)
	html := "<b>rich</b>"
	e := insertEntry(t, s, store.Entry{ContentType: "rich_text", Content: "rich", HTMLContent: &html, Preview: "rich"})
	if err := Paste(platwin.NewFake().Platform(), s, e, false, false); err != nil {
		t.Fatal(err)
	}
	if r.html[0] != "<b>rich</b>" || r.html[1] != "rich" {
		t.Fatalf("html writers = %v", r.html)
	}
}

func TestPasteRichPlainForcesText(t *testing.T) {
	s, _ := pasteStore(t)
	r := &recorders{}
	wireRecoders(r)
	html := "<b>rich</b>"
	e := insertEntry(t, s, store.Entry{ContentType: "rich_text", Content: "rich", HTMLContent: &html, Preview: "rich"})
	if err := Paste(platwin.NewFake().Platform(), s, e, true, false); err != nil {
		t.Fatal(err)
	}
	if len(r.text) != 1 || r.text[0] != "rich" {
		t.Fatalf("plain paste writers = %v", r.text)
	}
}

func TestPasteImageWritesPNG(t *testing.T) {
	s, dir := pasteStore(t)
	r := &recorders{}
	wireRecoders(r)
	png := []byte("\x89PNG\r\n\x1a\npaste-image")
	path, err := store.WriteAttachment(filepath.Join(dir, "attachments"), png, "png")
	if err != nil {
		t.Fatal(err)
	}
	e := insertEntry(t, s, store.Entry{ContentType: "image", Content: path, Preview: "[Image Content]", IsExternal: true})
	if err := Paste(platwin.NewFake().Platform(), s, e, false, false); err != nil {
		t.Fatal(err)
	}
	if string(r.image) != string(png) {
		t.Fatalf("image bytes = %q", r.image)
	}
}

func TestPasteFilesWritesPaths(t *testing.T) {
	s, _ := pasteStore(t)
	r := &recorders{}
	wireRecoders(r)
	e := insertEntry(t, s, store.Entry{ContentType: "file", Content: "C:\\a.pdf\nC:\\b.pdf", Preview: "C:\\a.pdf"})
	if err := Paste(platwin.NewFake().Platform(), s, e, false, false); err != nil {
		t.Fatal(err)
	}
	if len(r.files) != 2 || r.files[0] != "C:\\a.pdf" || r.files[1] != "C:\\b.pdf" {
		t.Fatalf("files = %v", r.files)
	}
}

func TestPasteSimulatesCtrlV(t *testing.T) {
	s, _ := pasteStore(t)
	wireRecoders(&recorders{})
	e := insertEntry(t, s, store.Entry{ContentType: "text", Content: "x", Preview: "x"})
	fake := platwin.NewFake()
	// Format paste: Ctrl+V.
	if err := Paste(fake.Platform(), s, e, false, true); err != nil {
		t.Fatal(err)
	}
	// Plain paste: bare V.
	if err := Paste(fake.Platform(), s, e, true, true); err != nil {
		t.Fatal(err)
	}
	if len(fake.PasteCalls) != 2 || fake.PasteCalls[0] != true || fake.PasteCalls[1] != false {
		t.Fatalf("PasteCalls = %v, want [true false]", fake.PasteCalls)
	}
}

func TestPasteBumpsUse(t *testing.T) {
	s, _ := pasteStore(t)
	wireRecoders(&recorders{})
	e := insertEntry(t, s, store.Entry{ContentType: "text", Content: "bump", Preview: "bump", Timestamp: 500, CreatedAt: 500, SortAt: 500})
	if err := Paste(platwin.NewFake().Platform(), s, e, false, false); err != nil {
		t.Fatal(err)
	}
	back, _ := s.Get(e.ID)
	if back.UseCount != 1 || back.SortAt <= 500 || back.LastUsedAt == 0 {
		t.Fatalf("bump: count=%d sort=%d last=%d", back.UseCount, back.SortAt, back.LastUsedAt)
	}
}

func TestPasteImageMissingAttachment(t *testing.T) {
	s, _ := pasteStore(t)
	wireRecoders(&recorders{})
	e := insertEntry(t, s, store.Entry{ContentType: "image", Content: filepath.Join(t.TempDir(), "gone.png"), Preview: "[Image Content]"})
	if err := Paste(platwin.NewFake().Platform(), s, e, false, false); err == nil {
		t.Fatal("missing attachment paste succeeded")
	}
}

func TestWireClipboardDefaults(t *testing.T) {
	// Restore the no-op defaults so other tests are unaffected by order.
	WireClipboard(nil, nil, nil, nil)
	if _, err := os.Stat("."); err != nil {
		t.Fatal(err)
	}
}
