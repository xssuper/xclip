package clipops

import (
	"strings"
	"testing"
	"xclip/internal/store"
)

func TestDetectContentTypeURL(t *testing.T) {
	cases := []string{
		"www.example.com",
		"https://example.com/path",
		"http://localhost:8080",
		"HTTPS://EXAMPLE.COM",
		"ftp://files.example.com",
	}
	for _, s := range cases {
		if got := DetectContentType(s); got != "url" {
			t.Errorf("DetectContentType(%q) = %q, want url", s, got)
		}
	}
	notURL := []string{
		"see https://x.com inside a sentence", // :// present but leading word isn't ascii scheme... actually contains "://" and split first part "see https" has spaces -> not all alnum -> not url
		"just text",
		"",
	}
	for _, s := range notURL {
		if got := DetectContentType(s); got == "url" {
			t.Errorf("DetectContentType(%q) = url, want not", s)
		}
	}
}

func TestDetectContentTypeCode(t *testing.T) {
	// Rust's score counts DISTINCT keywords present (contains is boolean per
	// keyword), plus punctuation bonuses; code needs score >= 2.
	cases := []string{
		"function foo() {\n  return 1;\n}",           // function+return+;+{} = 4
		"pub fn main() {}",                           // pub fn+{} = 2
		"import os\nimport sys\nx = 1;",              // import+; = 2
		"const x = 1;",                               // const+; = 2
		`{"key": "value", "n": 2}`,                   // {}/"/: JSON form
		"if (x) {\n  for (;;) {\n    break;\n  }\n}", // if (++for+{}+; = 5
		"a => b\nc => d;",                            // =>+; = 2
	}
	for _, s := range cases {
		if got := DetectContentType(s); got != "code" {
			t.Errorf("DetectContentType(%q) = %q, want code", s, got)
		}
	}
	// Single keyword, no punctuation: still text (score 1 < 2).
	for _, s := range []string{"import os\nimport sys", "a => b", "hello world"} {
		if got := DetectContentType(s); got == "code" {
			t.Errorf("DetectContentType(%q) = code, want text (score < 2)", s)
		}
	}
}

func TestDetectContentTypeText(t *testing.T) {
	for _, s := range []string{"hello world", "会议纪要", "a,b,c;d"} {
		if got := DetectContentType(s); got != "text" {
			t.Errorf("DetectContentType(%q) = %q, want text", s, got)
		}
	}
}

func TestBuildEntryPreviewTruncates(t *testing.T) {
	long := strings.Repeat("x", 600)
	got := BuildEntryPreview("text", long, nil)
	if len([]rune(got)) != TextPreviewMaxChars {
		t.Fatalf("preview runes = %d, want %d", len([]rune(got)), TextPreviewMaxChars)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("preview missing ellipsis: %q", got[len(got)-10:])
	}
}

func TestBuildEntryPreviewImage(t *testing.T) {
	if got := BuildEntryPreview("image", "C:\\x.png", nil); got != "[Image Content]" {
		t.Fatalf("image preview = %q", got)
	}
}

func TestBuildEntryPreviewWhitespace(t *testing.T) {
	// Edge whitespace renders visibly.
	got := BuildEntryPreview("text", "  indented  ", nil)
	if !strings.Contains(got, "·") {
		t.Fatalf("edge-whitespace preview lost visible spaces: %q", got)
	}
	// Whitespace-only content.
	got = BuildEntryPreview("text", "   \t  ", nil)
	if !strings.Contains(got, "·") || !strings.Contains(got, "→") {
		t.Fatalf("whitespace-only preview: %q", got)
	}
	// Plain content collapses newlines.
	got = BuildEntryPreview("text", "line1\nline2", nil)
	if got != "line1 line2" {
		t.Fatalf("plain preview = %q", got)
	}
}

func TestBuildEntryPreviewRichText(t *testing.T) {
	html := "<b>bold</b> text"
	got := BuildEntryPreview("rich_text", "bold text", &html)
	if got == "" || got == "[Rich Text Content]" {
		t.Fatalf("rich preview fell back: %q", got)
	}
	// Empty rich content falls back to the placeholder.
	got = BuildEntryPreview("rich_text", "", nil)
	if got != "[Rich Text Content]" {
		t.Fatalf("empty rich preview = %q, want placeholder", got)
	}
}

func TestCalcTextHashMatchesXClip(t *testing.T) {
	// normalize_text: \r\n and \r become \n, then str-hash. CRLF and LF forms
	// of the same text must hash alike (XClip's normalize_text).
	// The hash itself lives in the store now (clipops had a second copy of the
	// same function); this test pins the normalisation contract.
	a := store.CalcTextHash(NormalizeLineEndings("line1\r\nline2"))
	b := store.CalcTextHash(NormalizeLineEndings("line1\nline2"))
	if a != b {
		t.Fatalf("CRLF/LF hashes differ: %d vs %d", a, b)
	}
}
