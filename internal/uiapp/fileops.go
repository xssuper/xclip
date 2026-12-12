package uiapp

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/app"

	"xclip/internal/store"
)

// TextPreviewMaxBytes is the preview cap (XClip shows the first 100 KB).
const TextPreviewMaxBytes = 100 * 1024

// ReadTextFilePreview reads a text file for the detail pane: the first
// TextPreviewMaxBytes bytes when larger (truncated=true), an error when the
// file is missing or not valid UTF-8. Ported from XClip's
// read_text_file_preview.
func ReadTextFilePreview(path string) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	// One byte past the cap: os.ReadFile pulled the WHOLE file into memory (a
	// multi-gigabyte log) only to slice the first 100 KB off it.
	data, err := io.ReadAll(io.LimitReader(f, TextPreviewMaxBytes+1))
	if err != nil {
		return "", false, err
	}
	truncated := len(data) > TextPreviewMaxBytes
	if truncated {
		data = trimSplitRune(data[:TextPreviewMaxBytes])
	}
	if !utf8.Valid(data) {
		return "", false, errNotUTF8
	}
	return string(data), truncated, nil
}

// trimSplitRune drops the trailing bytes of a multi-byte rune that the cap cut
// in half, so the preview ends on a rune boundary instead of a broken glyph
// (which utf8.Valid would reject as a non-UTF-8 file).
func trimSplitRune(data []byte) []byte {
	for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
		tail := data[len(data)-i:]
		r, size := utf8.DecodeRune(tail)
		if r != utf8.RuneError || size > 1 {
			return data // the tail decodes: nothing to trim
		}
		if utf8.RuneStart(tail[0]) {
			// A lead byte whose continuation bytes were cut off.
			return data[:len(data)-i]
		}
	}
	return data
}

var errNotUTF8 = &previewError{"not valid UTF-8"}

type previewError struct{ msg string }

func (e *previewError) Error() string { return e.msg }

// OpenEntry opens an entry with its default application: files and videos go
// to the OS, images to the viewer, text/code/url entries have no file to open
// (the detail pane shows them).
func (a *App) OpenEntry(e store.Entry) error {
	switch e.ContentType {
	case "file", "video", "image":
	default:
		return nil // text/code/url/rich_text have no file to open
	}
	if a.OpenEntryWith != nil {
		return a.OpenEntryWith(e)
	}
	return openEntryDefault(e)
}

func openEntryDefault(e store.Entry) error {
	switch e.ContentType {
	case "file", "video", "image":
		path := strings.SplitN(e.Content, "\n", 2)[0]
		if path == "" {
			return nil
		}
		return app.OpenPath(path)
	default:
		return nil
	}
}

// RevealEntry shows an entry's file in its folder.
func (a *App) RevealEntry(e store.Entry) error {
	if e.ContentType != "file" && e.ContentType != "video" && e.ContentType != "image" {
		return nil
	}
	path := strings.SplitN(e.Content, "\n", 2)[0]
	if path == "" {
		return nil
	}
	return app.RevealPath(path)
}

// WatchEntryFile follows an entry's file for external-editor sync-back: when
// the file changes on disk (an editor saved it), wake fires so the list and
// detail refresh. XClip's content_handler watches the same way (#117).
func (a *App) WatchEntryFile(id int64, path string, wake func()) {
	if a.watches == nil {
		a.watches = map[int64]*app.DirectoryWatch{}
	}
	if old, ok := a.watches[id]; ok {
		// The selection callback runs on EVERY paint, not only on a selection
		// change: close+reopen here registered and destroyed a Win32 directory
		// watch per frame. Keep the existing one when it already follows this
		// path.
		if a.watchPaths[id] == path {
			return
		}
		old.Close()
		delete(a.watchPaths, id)
	}
	dir := filepath.Dir(path)
	w, err := app.WatchDirectory(dir, wake)
	if err != nil {
		return
	}
	a.watches[id] = w
	if a.watchPaths == nil {
		a.watchPaths = map[int64]string{}
	}
	a.watchPaths[id] = path
	a.watchedID = id
}

// UnwatchEntryFile stops following an entry's file.
func (a *App) UnwatchEntryFile(id int64) {
	if w, ok := a.watches[id]; ok {
		w.Close()
		delete(a.watches, id)
	}
	delete(a.watchPaths, id)
	if a.watchedID == id {
		a.watchedID = 0
	}
}
