package clipops

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"time"

	"xclip/internal/platwin"
	"xclip/internal/store"
)

// nowMillis is time.Now().UnixMilli.
func nowMillis() int64 { return time.Now().UnixMilli() }

// Paste writes an entry back to the clipboard in its stored format and
// records the use, XClip's copy_to_clipboard chain:
//
//	text/code/url  → SetClipboardText
//	rich_text      → SetClipboardHTML(html, plain) with the plain text beside it
//	image          → SetClipboardImage(the attachment's bytes)
//	file/video     → SetClipboardFiles(the stored paths)
//
// plainText forces the text flavour for every type (the plain-paste hotkey).
// simulatePaste then sends Ctrl+V (or bare V) to the focused application, so
// the paste lands at the cursor instead of waiting for the user's keys.
func Paste(plat platwin.Platform, s *store.Store, e store.Entry, plainText, simulatePaste bool) error {
	if err := writeClipboard(e, plainText); err != nil {
		return err
	}
	if err := s.BumpUse(e.ID, nowMillis()); err != nil {
		return err
	}
	if simulatePaste && plat.Paste != nil {
		if err := plat.Paste.Paste(!plainText); err != nil {
			return err
		}
	}
	return nil
}

// writeClipboard puts the entry's content on the system clipboard.
func writeClipboard(e store.Entry, plainText bool) error {
	switch e.ContentType {
	case "rich_text":
		if plainText || e.HTMLContent == nil {
			return setClipText(e.Content)
		}
		return setClipHTML(*e.HTMLContent, e.Content)
	case "image":
		data, err := os.ReadFile(e.Content)
		if err != nil {
			return fmt.Errorf("clipops: read image attachment: %w", err)
		}
		// The clipboard image API takes PNG only. Captures are already PNG (the
		// read path converts), but a FILE copy keeps its original bytes — a GIF,
		// JPG or BMP attachment would fail here. Transcode anything else.
		if !isPNG(data) {
			data, err = toPNG(data)
			if err != nil {
				return fmt.Errorf("clipops: transcode image attachment: %w", err)
			}
		}
		return setClipImage(data)
	case "file", "video":
		paths := splitPaths(e.Content)
		if len(paths) == 0 {
			return fmt.Errorf("clipops: empty file list")
		}
		return setClipFiles(paths)
	default: // text, code, url
		return setClipText(e.Content)
	}
}

func splitPaths(content string) []string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// The four writers are variables so tests (and the app, which wires Viva's
// clipboard APIs) can inject them; the defaults call the platform layer.
var (
	setClipText  = func(string) error { return nil }
	setClipHTML  = func(html, alt string) error { return nil }
	setClipImage = func([]byte) error { return nil }
	setClipFiles = func([]string) error { return nil }
)

// WireClipboard points the writers at Viva's clipboard APIs (the app calls
// this once at boot; tests inject fakes).
func WireClipboard(text func(string) error, html func(string, string) error, image func([]byte) error, files func([]string) error) {
	if text != nil {
		setClipText = text
	}
	if html != nil {
		setClipHTML = html
	}
	if image != nil {
		setClipImage = image
	}
	if files != nil {
		setClipFiles = files
	}
}

// WriteClipboardForTest is writeClipboard exported for the e2e tests: the
// write-back half of Paste without the bump (the model bumps separately).
func WriteClipboardForTest(e store.Entry, plainText bool) error {
	return writeClipboard(e, plainText)
}

// isPNG reports whether data carries the PNG signature.
func isPNG(data []byte) bool {
	return len(data) >= 8 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G'
}

// toPNG decodes any image format the thumbnail decoders know and re-encodes it
// as PNG (the clipboard image API's only input).
func toPNG(data []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
