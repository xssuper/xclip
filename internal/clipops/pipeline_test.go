package clipops

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"xclip/internal/stablehash"
	"xclip/internal/store"
)

func newPipeline(t *testing.T) (*Pipeline, *store.Store, string) {
	t.Helper()
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	dataDir := t.TempDir()
	p := &Pipeline{Store: s, DataDir: dataDir, Dedup: true, Persistent: true}
	return p, s, dataDir
}

func TestCaptureTextInserts(t *testing.T) {
	p, s, _ := newPipeline(t)
	entry, merged, err := p.Capture(CaptureInput{
		Kind: CaptureText, Text: "hello world", SourceApp: "notepad", Timestamp: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if merged {
		t.Fatal("first capture merged")
	}
	if entry.ID == 0 {
		t.Fatal("insert returned id 0")
	}
	if entry.ContentType != "text" {
		t.Fatalf("content type = %q, want text", entry.ContentType)
	}
	back, err := s.Get(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Content != "hello world" || back.Preview != "hello world" || back.SourceApp != "notepad" {
		t.Fatalf("stored entry mismatch: %+v", back)
	}
}

func TestCaptureDetectsURLAndCode(t *testing.T) {
	p, _, _ := newPipeline(t)
	url, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "https://example.com", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	if url.ContentType != "url" {
		t.Fatalf("url capture type = %q", url.ContentType)
	}
	code, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "const x = 1; function f() {}", Timestamp: 2})
	if err != nil {
		t.Fatal(err)
	}
	if code.ContentType != "code" {
		t.Fatalf("code capture type = %q", code.ContentType)
	}
}

func TestCaptureDedupMerges(t *testing.T) {
	p, s, _ := newPipeline(t)
	first, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "dup me", SourceApp: "a", Timestamp: 1000})
	if err != nil {
		t.Fatal(err)
	}
	second, merged, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "dup me", SourceApp: "b", Timestamp: 2000})
	if err != nil {
		t.Fatal(err)
	}
	if !merged {
		t.Fatal("second capture did not merge")
	}
	if second.ID != first.ID {
		t.Fatalf("merged into id %d, want %d", second.ID, first.ID)
	}
	_, total, err := s.List(store.ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("total = %d, want 1 (deduped)", total)
	}
	back, _ := s.Get(first.ID)
	if back.SortAt != 2000 {
		t.Fatalf("merged sort_at = %d, want 2000", back.SortAt)
	}
	if back.UseCount != 1 {
		t.Fatalf("merged use_count = %d, want 1", back.UseCount)
	}
	if back.SourceApp != "b" {
		t.Fatalf("merged source_app = %q, want b (XClip's UPDATE writes the new source)", back.SourceApp)
	}
}

func TestCaptureDedupDisabled(t *testing.T) {
	p, s, _ := newPipeline(t)
	p.Dedup = false
	if _, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "same", Timestamp: 1}); err != nil {
		t.Fatal(err)
	}
	if _, merged, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "same", Timestamp: 2}); err != nil || merged {
		t.Fatalf("dedup off: merged=%v err=%v", merged, err)
	}
	_, total, _ := s.List(store.ListFilter{Limit: 10})
	if total != 2 {
		t.Fatalf("total = %d, want 2 with dedup off", total)
	}
}

func TestCaptureRichPreservesHTML(t *testing.T) {
	p, s, _ := newPipeline(t)
	html := "<b>rich</b>"
	rich, _, err := p.Capture(CaptureInput{Kind: CaptureRichText, Text: "rich", HTML: html, Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rich.ContentType != "rich_text" {
		t.Fatalf("rich type = %q", rich.ContentType)
	}
	// A plain re-capture of the same text must keep the existing HTML and
	// upgrade the type (preserve_rich_format).
	plain, merged, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "rich", Timestamp: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !merged || plain.ID != rich.ID {
		t.Fatalf("plain re-capture: merged=%v id=%d want %d", merged, plain.ID, rich.ID)
	}
	back, _ := s.Get(rich.ID)
	if back.ContentType != "rich_text" {
		t.Fatalf("type downgraded to %q", back.ContentType)
	}
	if back.HTMLContent == nil || *back.HTMLContent != html {
		t.Fatalf("html lost: %v", back.HTMLContent)
	}
}

func TestCaptureImageWritesAttachment(t *testing.T) {
	p, s, dataDir := newPipeline(t)
	png := []byte("\x89PNG\r\n\x1a\npixeldata")
	entry, _, err := p.Capture(CaptureInput{Kind: CaptureImage, ImageBytes: png, Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	if entry.ContentType != "image" {
		t.Fatalf("type = %q", entry.ContentType)
	}
	if !entry.IsExternal {
		t.Fatal("image entry not external")
	}
	want := filepath.Join(dataDir, "attachments", fmt.Sprintf("img_%x.png", stablehash.Bytes(png)))
	if entry.Content != want {
		t.Fatalf("attachment path = %q, want %q", entry.Content, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("attachment missing: %v", err)
	}
	back, _ := s.Get(entry.ID)
	if back.ContentHash != int64(stablehash.Bytes(png)) {
		t.Fatalf("content hash = %d, want %d", back.ContentHash, hashOf(png))
	}
}

func TestCaptureImageFileCopiesIntoAttachments(t *testing.T) {
	p, _, _ := newPipeline(t)
	src := filepath.Join(t.TempDir(), "copied.png")
	png := []byte("\x89PNG\r\n\x1a\nfrom-file")
	if err := os.WriteFile(src, png, 0o644); err != nil {
		t.Fatal(err)
	}
	entry, _, err := p.Capture(CaptureInput{Kind: CaptureFiles, Files: []string{src}, Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	if entry.ContentType != "image" {
		t.Fatalf("file .png type = %q, want image", entry.ContentType)
	}
	if entry.Content == src {
		t.Fatal("external temp path kept instead of copied attachment")
	}
	if _, err := os.Stat(entry.Content); err != nil {
		t.Fatalf("copied attachment missing: %v", err)
	}
}

func TestCaptureFilesClassifies(t *testing.T) {
	p, _, _ := newPipeline(t)
	cases := []struct {
		file string
		want string
	}{
		{"a.gif", "image"},
		{"b.png", "image"},
		{"c.MP4", "video"},
		{"d.mkv", "video"},
		{"e.pdf", "file"},
		{"f.docx", "file"},
	}
	for i, c := range cases {
		path := filepath.Join(t.TempDir(), c.file)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		entry, _, err := p.Capture(CaptureInput{Kind: CaptureFiles, Files: []string{path}, Timestamp: int64(10 + i)})
		if err != nil {
			t.Fatal(err)
		}
		if entry.ContentType != c.want {
			t.Errorf("%s: type = %q, want %q", c.file, entry.ContentType, c.want)
		}
	}
	// Multiple files are always "file".
	multi, _, err := p.Capture(CaptureInput{Kind: CaptureFiles, Files: []string{"a.png", "b.pdf"}, Timestamp: 99})
	if err != nil {
		t.Fatal(err)
	}
	if multi.ContentType != "file" {
		t.Fatalf("multi-file type = %q, want file", multi.ContentType)
	}
}

func TestCaptureSessionMode(t *testing.T) {
	p, s, dataDir := newPipeline(t)
	p.Persistent = false
	png := []byte("\x89PNG\r\n\x1a\nsession-pixel")
	entry, _, err := p.Capture(CaptureInput{Kind: CaptureImage, ImageBytes: png, Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	sessionAtt := filepath.Join(store.SessionRoot(dataDir), "attachments")
	want := filepath.Join(sessionAtt, fmt.Sprintf("img_%x.png", stablehash.Bytes(png)))
	if entry.Content != want {
		t.Fatalf("session image path = %q, want %q", entry.Content, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("session attachment missing: %v", err)
	}
	// Session entries do not go into the DB (XClip keeps them in memory);
	// the store count stays zero and SweepSession finds nothing referenced.
	_, total, _ := s.List(store.ListFilter{Limit: 10})
	if total != 0 {
		t.Fatalf("session entry hit the DB: total=%d", total)
	}
	if entry.ID >= 0 {
		t.Fatalf("session entry id = %d, want negative", entry.ID)
	}
}

func TestCaptureLineEndingNormalisation(t *testing.T) {
	p, s, _ := newPipeline(t)
	entry, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "a\r\nb\rc", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	back, _ := s.Get(entry.ID)
	if back.Content != "a\nb\nc" {
		t.Fatalf("content = %q, want LF-normalised", back.Content)
	}
}

func TestSweepSessionPipeline(t *testing.T) {
	p, _, _ := newPipeline(t)
	p.Persistent = false
	png := []byte("\x89PNG\r\n\x1a\nsweep-me")
	entry, _, err := p.Capture(CaptureInput{Kind: CaptureImage, ImageBytes: png, Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	// While the entry is in session history, the sweep keeps its file.
	kept, err := p.SweepSession(nil)
	if err != nil {
		t.Fatal(err)
	}
	if kept != 0 {
		t.Fatalf("referenced session attachment swept: removed=%d", kept)
	}
	// Clear the session history (as delete/clear does), then sweep.
	p.session = nil
	removed, err := p.SweepSession(nil)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(entry.Content); !os.IsNotExist(err) {
		t.Fatalf("swept attachment survived: %v", err)
	}
}

func hexOf(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, hexdigits[v>>4], hexdigits[v&0xf])
	}
	return string(out)
}

func hashOf(b []byte) uint64 {
	return stablehash.Bytes(b)
}

func TestSessionDedupMergesInMemory(t *testing.T) {
	p, _, _ := newPipeline(t)
	p.Persistent = false
	// Same text twice in session mode: the second merges into the first
	// (in-memory match), not a duplicate row.
	first, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "session dup", Timestamp: 1000})
	if err != nil {
		t.Fatal(err)
	}
	second, merged, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "session dup", Timestamp: 2000})
	if err != nil {
		t.Fatal(err)
	}
	if !merged {
		t.Fatal("session re-capture did not merge")
	}
	if second.ID != first.ID {
		t.Fatalf("session ids differ: %d vs %d", second.ID, first.ID)
	}
	if len(p.SessionEntries()) != 1 {
		t.Fatalf("session entries = %d, want 1", len(p.SessionEntries()))
	}
}

func TestSessionIDsAreMonotonic(t *testing.T) {
	p, _, _ := newPipeline(t)
	p.Persistent = false
	// Two captures in the same millisecond get distinct ids (the old
	// -timestamp/1000 collided).
	a, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "a", Timestamp: 5000})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "b", Timestamp: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("same-millisecond session ids collide: %d", a.ID)
	}
	if a.ID >= 0 || b.ID >= 0 {
		t.Fatalf("session ids not negative: %d %d", a.ID, b.ID)
	}
}

func TestPipelineTagsSensitive(t *testing.T) {
	p, s, _ := newPipeline(t)
	p.Privacy = SensitiveInfo{Enabled: true, Kinds: []string{"phone"}}
	entry, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "call 13812345678", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tag := range entry.Tags {
		if tag == "sensitive" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tags = %v, want sensitive", entry.Tags)
	}
	back, err := s.Get(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Tags) != 1 || back.Tags[0] != "sensitive" {
		t.Fatalf("stored tags = %v", back.Tags)
	}
	// Off: no tag.
	p.Privacy = SensitiveInfo{}
	entry2, _, err := p.Capture(CaptureInput{Kind: CaptureText, Text: "call 13912345678", Timestamp: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(entry2.Tags) != 0 {
		t.Fatalf("tags with privacy off = %v", entry2.Tags)
	}
}

// TestApplySettingsTrimsHistoryNow: lowering 记录上限 in Settings has to trim
// the store at once — the cap used to be applied only in the insert path, so
// the excess rows survived until the next capture.
func TestApplySettingsTrimsHistoryNow(t *testing.T) {
	p, s, _ := newPipeline(t)
	ids := make([]int64, 0, 10)
	for i := 0; i < 10; i++ {
		entry, _, err := p.Capture(CaptureInput{
			Kind: CaptureText, Text: fmt.Sprintf("entry %d", i), SourceApp: "t",
			Timestamp: int64(1000 + i),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, entry.ID)
	}
	// The two oldest are pinned and tagged: the trim must spare both.
	if err := s.SetPinned(ids[0], true, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTags(ids[1], []string{"keep"}); err != nil {
		t.Fatal(err)
	}

	p.ApplySettings(true, true, 5, SensitiveInfo{})

	entries, total, err := s.List(store.ListFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 {
		t.Fatalf("total = %d, want 5 right after ApplySettings(5)", total)
	}
	loose := 0
	survivors := map[int64]bool{}
	for _, e := range entries {
		survivors[e.ID] = true
		if !e.IsPinned && len(e.Tags) == 0 {
			loose++
		}
	}
	if loose > 5 {
		t.Fatalf("unpinned/untagged entries = %d, want at most 5", loose)
	}
	if !survivors[ids[0]] {
		t.Fatal("the pinned entry was trimmed")
	}
	if !survivors[ids[1]] {
		t.Fatal("the tagged entry was trimmed")
	}
	// A raised cap must delete nothing.
	p.ApplySettings(true, true, 50, SensitiveInfo{})
	if _, total, _ := s.List(store.ListFilter{Limit: 100}); total != 5 {
		t.Fatalf("raising the cap changed the store: total = %d, want 5", total)
	}
}
