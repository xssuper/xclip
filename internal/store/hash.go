package store

import (
	"strings"

	"xclip/internal/stablehash"
)

// CalcTextHash is the stored content hash of text: normalise line endings,
// then the stable str hash (XClip calc_text_hash). clipops delegates here so
// dedup queries and inserts agree.
func CalcTextHash(content string) int64 {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return int64(stablehash.Text(normalized))
}
