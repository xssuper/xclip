// Package clipops is the capture pipeline: classify clipboard content, build
// its preview, dedup against history, and persist — ported from
// tiez-clipboard's src-tauri/src/services/clipboard/{pipeline,utils}.rs.
package clipops

import (
	"regexp"
	"strings"
	"unicode"

	"tiez/internal/stablehash"
)

// Preview and content limits, from clipboard/utils.rs.
const (
	TextPreviewMaxChars  = 500
	TextPreviewTruncated = TextPreviewMaxChars - 3
	HTMLPreviewMaxChars  = 5000
	HTMLPreviewMaxRows   = 10
	RemoteImageMaxBytes  = 8 * 1024 * 1024
)

const richTextPreviewFallback = "[Rich Text Content]"

var whitespaceRe = regexp.MustCompile(`\s+`)

// IsTextType reports whether a content type stores plain-ish text.
func IsTextType(contentType string) bool {
	switch contentType {
	case "text", "code", "url", "rich_text":
		return true
	}
	return false
}

// NormalizeLineEndings folds CRLF and CR to LF, everywhere TieZ does.
func NormalizeLineEndings(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func isWhitespaceOnly(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if !unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func hasEdgeWhitespace(text string) bool {
	normalized := NormalizeLineEndings(text)
	return normalized != "" && normalized != strings.TrimSpace(normalized)
}

// VisibleWhitespacePreview renders spaces and tabs visibly in list previews
// without changing stored content (utils.rs visible_whitespace_preview).
func VisibleWhitespacePreview(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch r {
		case ' ':
			b.WriteRune('·')
		case '\t':
			b.WriteRune('→')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func collapsePreviewWhitespace(text string) string {
	normalized := NormalizeLineEndings(text)
	normalized = strings.ReplaceAll(normalized, "\n", " ")
	return strings.TrimSpace(whitespaceRe.ReplaceAllString(normalized, " "))
}

// DetectContentType classifies text as url, code or text, ported from
// utils.rs detect_content_type: a leading www./scheme:// form is a url; a
// code-keyword score of 2+ (plus punctuation bonuses) is code; a JSON-like
// brace form is code; everything else is text.
func DetectContentType(text string) string {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "www.") {
		return "url"
	}
	if i := strings.Index(trimmed, "://"); i >= 0 {
		scheme := trimmed[:i]
		if scheme != "" && allASCIIAlnumPlusMinusDot(scheme) {
			return "url"
		}
	}

	score := 0
	keywords := []string{
		"import ", "const ", "let ", "var ", "function ", "class ", "pub fn ",
		"impl ", "#include", "package ", "interface ", "namespace ", "void ",
		"return ", "if (", "for (", "while (", "=>",
	}
	for _, k := range keywords {
		if strings.Contains(text, k) {
			score++
		}
	}
	if strings.Contains(text, ";") {
		score++
	}
	if strings.Contains(text, "{") && strings.Contains(text, "}") {
		score++
	}
	if strings.Contains(text, "</") && strings.Contains(text, ">") {
		score += 2
	}
	if score >= 2 {
		return "code"
	}
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") &&
		strings.Contains(text, ":") && strings.Contains(text, `"`) {
		return "code"
	}
	return "text"
}

func allASCIIAlnumPlusMinusDot(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '+', r == '-', r == '.':
		default:
			return false
		}
	}
	return true
}

// looksLikeHTMLFragment is the shallow check utils.rs uses for previews: a
// tag open plus a closing angle bracket.
func looksLikeHTMLFragment(text string) bool {
	return strings.Contains(text, "<") && strings.Contains(text, ">")
}

// BuildEntryPreview renders the list preview for an entry, ported from
// utils.rs build_entry_preview: "[Image Content]" for images, visible
// whitespace for whitespace-only or edge-whitespace text, derived plain text
// for rich text (falling back to "[Rich Text Content]"), collapsed whitespace
// otherwise, truncated at TextPreviewMaxChars with an ellipsis.
func BuildEntryPreview(contentType, content string, html *string) string {
	if contentType == "image" {
		return "[Image Content]"
	}
	lineContent := NormalizeLineEndings(content)
	var previewText string
	isRich := contentType == "rich_text"
	if !isRich && contentType != "file" && contentType != "video" &&
		(isWhitespaceOnly(lineContent) || hasEdgeWhitespace(lineContent)) {
		previewText = VisibleWhitespacePreview(lineContent)
	} else if isRich {
		cleanText := DeriveRichTextContent(content, html)
		preview := collapsePreviewWhitespace(cleanText)
		normalizedContent := collapsePreviewWhitespace(content)
		if cleanText == "" || preview == "" ||
			(html == nil && looksLikeHTMLFragment(content) && preview == normalizedContent) {
			if isWhitespaceOnly(lineContent) {
				previewText = VisibleWhitespacePreview(lineContent)
			} else {
				previewText = richTextPreviewFallback
			}
		} else if hasEdgeWhitespace(cleanText) {
			previewText = VisibleWhitespacePreview(cleanText)
		} else {
			previewText = preview
		}
	} else {
		previewText = collapsePreviewWhitespace(NormalizeClipboardPlainText(content))
	}
	runes := []rune(previewText)
	if len(runes) > TextPreviewMaxChars {
		return string(runes[:TextPreviewTruncated]) + "..."
	}
	return previewText
}

// NormalizeClipboardPlainText strips a CF_HTML header block from text that is
// really one (utils.rs normalize_clipboard_plain_text); without the header
// machinery it normalises line endings and returns the text.
func NormalizeClipboardPlainText(text string) string {
	normalized := NormalizeLineEndings(text)
	if !looksLikeCFHTMLHeaderText(normalized) {
		return normalized
	}
	// Aggressively strip header metadata lines (the parse_cf_html path needs
	// byte offsets; the line-strip covers the clipboard's plain-text twin).
	var out []string
	inHeader := true
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if inHeader {
			isHeaderKey := strings.HasPrefix(lower, "version:") ||
				strings.HasPrefix(lower, "starthtml:") ||
				strings.HasPrefix(lower, "endhtml:") ||
				strings.HasPrefix(lower, "startfragment:") ||
				strings.HasPrefix(lower, "endfragment:") ||
				strings.HasPrefix(lower, "sourceurl:")
			if isHeaderKey || trimmed == "" {
				continue
			}
			inHeader = false
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func looksLikeCFHTMLHeaderText(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	return strings.HasPrefix(lower, "version:") && strings.Contains(lower, "startfragment:")
}

// DeriveRichTextContent picks the plain text a rich-text entry shows, ported
// from utils.rs derive_rich_text_content: prefer the clipboard's own plain
// text unless it looks like a CF_HTML header or an HTML fragment; otherwise
// strip tags from the HTML; otherwise sanitise the content.
func DeriveRichTextContent(content string, html *string) string {
	linePlain := NormalizeLineEndings(content)
	if linePlain != "" && !looksLikeCFHTMLHeaderText(linePlain) && !looksLikeHTMLFragment(linePlain) {
		return linePlain
	}
	if html != nil {
		if text := ExtractPlainTextFromHTMLish(*html); text != "" {
			return text
		}
	}
	if looksLikeHTMLFragment(content) {
		if text := ExtractPlainTextFromHTMLish(content); text != "" {
			return text
		}
	}
	return SanitizeRichTextPlainText(content)
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// ExtractPlainTextFromHTMLish strips tags and collapses entity whitespace —
// the preview-grade extraction utils.rs uses (full fidelity lives in P2's
// rich preview work).
func ExtractPlainTextFromHTMLish(html string) string {
	text := tagRe.ReplaceAllString(html, " ")
	text = strings.NewReplacer(
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'",
	).Replace(text)
	return collapsePreviewWhitespace(text)
}

func SanitizeRichTextPlainText(content string) string {
	return strings.TrimSpace(NormalizeLineEndings(content))
}

// CalcTextHash is TieZ's calc_text_hash: normalise line endings, then the
// stable str hash. Content hashes stored in the DB depend on it.
func CalcTextHash(content string) int64 {
	normalized := NormalizeLineEndings(content)
	return int64(stablehash.Text(normalized))
}

// CalcImageHashFromBytes is calc_image_hash_from_bytes.
func CalcImageHashFromBytes(data []byte) int64 {
	return int64(stablehash.Bytes(data))
}
