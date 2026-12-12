package store

import (
	"encoding/base64"
	"os"
	"strings"

	"xclip/internal/stablehash"
)

// CalcTextHash is the stored content hash of text: normalise line endings,
// then the stable str hash (XClip calc_text_hash). clipops delegates here so
// dedup queries and inserts agree.
func CalcTextHash(content string) int64 {
	return int64(stablehash.Text(normalizeLineEndings(content)))
}

func normalizeLineEndings(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// syncHashableType is the content-type whitelist of the sync content hash.
func syncHashableType(contentType string) bool {
	switch contentType {
	case "image", "text", "code", "url", "rich_text", "file", "video":
		return true
	}
	return false
}

// CalcSyncContentHash is the cloud-sync content hash: FNV-1a 32-bit (offset
// 2166136261, prime 16777619) over an image's bytes or the normalised text, as
// a signed 64-bit value; 0 for a type that does not hash. syncsvc delegates to
// it, so a tombstone this package writes and the item a peer stores for the
// same content can never land in two different hash spaces.
func CalcSyncContentHash(contentType, content string) int64 {
	hash, _ := syncContentHash(contentType, content)
	return hash
}

// syncContentHash is CalcSyncContentHash plus whether an image reference
// resolved to its bytes. resolved=false means the hash covers the reference
// string instead: no peer can compute the same value, so a tombstone keyed on
// it would never match anything.
func syncContentHash(contentType, content string) (int64, bool) {
	if !syncHashableType(contentType) {
		return 0, false
	}
	var data []byte
	resolved := true
	if contentType == "image" {
		data, resolved = syncImageBytes(content)
	} else {
		data = []byte(normalizeLineEndings(content))
	}
	var hash uint32 = 2166136261
	for _, b := range data {
		hash ^= uint32(b)
		hash *= 16777619
	}
	if hash == 0 {
		return 1, resolved
	}
	return int64(hash), resolved
}

// syncImageBytes resolves an image reference to the bytes the wire hash covers:
// the file's contents for a path, the decoded payload for a data: URL, and the
// reference itself (resolved=false) when neither reads.
func syncImageBytes(content string) ([]byte, bool) {
	trimmed := strings.TrimSpace(content)
	if _, err := os.Stat(trimmed); err == nil && !strings.HasPrefix(trimmed, "data:") {
		if data, err := os.ReadFile(trimmed); err == nil {
			return data, true
		}
		return []byte(trimmed), false
	}
	if _, payload, ok := strings.Cut(trimmed, ","); ok {
		if data, err := decodeBase64Any(strings.NewReplacer("\r", "", "\n", "").Replace(payload)); err == nil {
			return data, true
		}
	}
	return []byte(trimmed), false
}

func decodeBase64Any(s string) ([]byte, error) {
	if data, err := base64.StdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	return base64.URLEncoding.DecodeString(s)
}
