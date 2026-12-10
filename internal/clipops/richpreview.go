package clipops

import (
	"regexp"
	"strings"
)

// Rich-text display decisions, ported from tiez-clipboard's
// src/features/clipboard/lib/richPreview.ts: when the source app's bitmap
// stands in for rich content instead of its text.

var tabularRichHTMLRe = regexp.MustCompile(`(?i)<(table|tr|td|th|thead|tbody|tfoot|colgroup|col)\b`)

var spreadsheetSourceRe = regexp.MustCompile(`(?i)\b(excel|et|wpssheet|wps表格|sheet|spreadsheet|calc)\b`)

var spreadsheetAppRe = regexp.MustCompile(`(?i)(?:^|[\\/])(excel|et|wps|wpssheet|soffice)(?:\.exe|\.app)?$`)

// IsAnimatedGifSrc reports whether an image src is an animated GIF (the src
// or its extension says so).
func IsAnimatedGifSrc(src string) bool {
	value := strings.ToLower(strings.TrimSpace(src))
	if value == "" {
		return false
	}
	return strings.HasPrefix(value, "data:image/gif") ||
		regexp.MustCompile(`(?i)\.gif(?:$|[?#])`).MatchString(value)
}

// RichHTMLLooksTabular reports whether the HTML is table-shaped.
func RichHTMLLooksTabular(html string) bool {
	if html == "" {
		return false
	}
	return tabularRichHTMLRe.MatchString(html)
}

// IsSpreadsheetLikeSource reports whether any candidate (source app name or
// path) looks like a spreadsheet application.
func IsSpreadsheetLikeSource(candidates ...string) bool {
	for _, candidate := range candidates {
		value := strings.TrimSpace(candidate)
		if value == "" {
			continue
		}
		if spreadsheetAppRe.MatchString(value) || spreadsheetSourceRe.MatchString(value) {
			return true
		}
	}
	return false
}

// RichDisplayInput is the decision input (richPreview.ts preferRichImageFallback).
type RichDisplayInput struct {
	ImageSrc      string
	Text          string
	HTML          string
	SourceApp     string
	SourceAppPath string
}

// PreferRichImageFallback reports whether the source app's bitmap should stand
// in for the content: an animated GIF always; content with no text; or a
// tabular rich text from a spreadsheet-like source. Text reads better as text
// otherwise.
func PreferRichImageFallback(in RichDisplayInput) bool {
	if IsAnimatedGifSrc(in.ImageSrc) {
		return true
	}
	if strings.TrimSpace(in.Text) == "" {
		return true
	}
	return RichHTMLLooksTabular(in.HTML) && IsSpreadsheetLikeSource(in.SourceApp, in.SourceAppPath)
}

// RichDisplayMode is what the list/detail shows for a rich entry.
type RichDisplayMode int

const (
	// RichDisplayText shows the plain text (the default).
	RichDisplayText RichDisplayMode = iota
	// RichDisplayImage shows the bitmap (GIF/spreadsheet/no-text fallback).
	RichDisplayImage
)

// RichDisplay decides how a rich-text entry renders.
func RichDisplay(text, html, sourceApp, sourceAppPath, imageSrc string) RichDisplayMode {
	if PreferRichImageFallback(RichDisplayInput{
		ImageSrc: imageSrc, Text: text, HTML: html,
		SourceApp: sourceApp, SourceAppPath: sourceAppPath,
	}) {
		return RichDisplayImage
	}
	return RichDisplayText
}
