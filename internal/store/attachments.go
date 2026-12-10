package store

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tiez/internal/stablehash"
)

// ImageExtensionFromMagic names an image's extension from its magic bytes,
// ported from tiez-clipboard's database.rs. Empty string when unrecognised.
func ImageExtensionFromMagic(b []byte) string {
	switch {
	case len(b) >= 4 && string(b[:4]) == "GIF8":
		return "gif"
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "png"
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "jpg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	case len(b) >= 2 && string(b[:2]) == "BM":
		return "bmp"
	default:
		return ""
	}
}

// SessionRoot is where session-only mode (persistence off) keeps its images:
// <data>/session, emptied at startup and swept as entries leave.
func SessionRoot(dataDir string) string { return filepath.Join(dataDir, "session") }

// AttachmentsRoot is the permanent content-addressed attachment directory.
func AttachmentsRoot(dataDir string) string { return filepath.Join(dataDir, "attachments") }

// SessionAttachmentsRoot is the session directory's attachments folder, the
// one sweep_session_files reads.
func SessionAttachmentsRoot(dataDir string) string {
	return filepath.Join(SessionRoot(dataDir), "attachments")
}

// WriteAttachment stores bytes content-addressed as img_<hash>.<ext> in dir
// and returns the path. Written to a temp file and renamed into place; an
// existing file of the wrong size (a write cut short by a crash or a full
// disk) is rewritten instead of being reused for good. Ported from
// database.rs write_attachment.
func WriteAttachment(dir string, data []byte, ext string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("attachments: mkdir: %w", err)
	}
	name := fmt.Sprintf("img_%x.%s", stablehash.Bytes(data), ext)
	path := filepath.Join(dir, name)
	if info, err := os.Stat(path); err == nil && info.Size() == int64(len(data)) {
		return path, nil
	}
	temp := filepath.Join(dir, fmt.Sprintf(".%s.%d.tmp", name, os.Getpid()))
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return "", fmt.Errorf("attachments: write temp: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		os.Remove(temp)
		return "", fmt.Errorf("attachments: rename: %w", err)
	}
	return path, nil
}

// SweepSessionAttachments deletes files under <data>/session/attachments that
// no kept content references, and returns how many were removed. keep holds
// the content strings (or paths) of the session entries still shown; a file
// whose name appears in any of them survives. Ported from pipeline.rs
// sweep_session_files (the thumbnail-cache eviction rides along in P2).
func SweepSessionAttachments(dataDir string, keep []string) (int, error) {
	dir := SessionAttachmentsRoot(dataDir)
	files, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		name := f.Name()
		referenced := false
		for _, text := range keep {
			if strings.Contains(text, name) {
				referenced = true
				break
			}
		}
		if referenced {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed++
		}
	}
	return removed, nil
}

// ClearSessionRoot empties the whole session directory, as TieZ does at
// startup: the previous run's session images are unreachable now.
func ClearSessionRoot(dataDir string) error {
	root := SessionRoot(dataDir)
	if err := os.RemoveAll(root); err != nil {
		return fmt.Errorf("attachments: clear session: %w", err)
	}
	return os.MkdirAll(root, 0o755)
}

// ImageHashOf hashes an image reference (a file path or a data: URL) the way
// clipboard_repo.rs find_by_content does for image dedup; false when neither
// reads as an image.
func ImageHashOf(content string) (int64, bool) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return 0, false
	}
	if !strings.HasPrefix(trimmed, "data:") {
		if info, err := os.Stat(trimmed); err == nil && !info.IsDir() {
			if data, err := os.ReadFile(trimmed); err == nil {
				return int64(stablehash.Bytes(data)), true
			}
		}
		return 0, false
	}
	// data:<mime>;base64,<payload>
	parts := strings.SplitN(trimmed, ",", 2)
	if len(parts) != 2 {
		return 0, false
	}
	payload := strings.NewReplacer("\r", "", "\n", "").Replace(parts[1])
	if payload == "" {
		return 0, false
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return 0, false
	}
	return int64(stablehash.Bytes(data)), true
}
