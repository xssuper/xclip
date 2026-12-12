package platwin

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// ParseCFHTML extracts the fragment from a CF_HTML block, the format Windows
// clipboard readers find under the registered "HTML Format": header lines of
// byte offsets (StartHTML/EndHTML/StartFragment/EndFragment) followed by the
// HTML itself. Ported from the original utils.rs parse_cf_html:
//   - the block may be UTF-16LE (BOM or the every-other-NUL heuristic);
//   - full-document offsets (StartHTML/EndHTML) win over fragment offsets;
//   - offsets that fall outside the data or split a character fall back to
//     the <!--StartFragment--> markers;
//   - a last-resort header-line strip covers malformed blocks.
//
// Fragment-only results go through repairHTMLFragment (XClip repairs a missing
// opening bracket).
func ParseCFHTML(block []byte) (string, bool) {
	if len(block) == 0 {
		return "", false
	}
	utf16LE := detectUTF16LE(block)
	rawStr := block
	if utf16LE {
		rawStr = decodeUTF16LE(block)
	}
	text := string(rawStr)

	startHTML, endHTML := offset(text, "StartHTML:"), offset(text, "EndHTML:")
	startFrag, endFrag := offset(text, "StartFragment:"), offset(text, "EndFragment:")

	s, e, isFullDoc := 0, 0, false
	switch {
	case startHTML != nil && endHTML != nil:
		s, e, isFullDoc = *startHTML, *endHTML, true
	case startFrag != nil && endFrag != nil:
		s, e = *startFrag, *endFrag
	}
	if s < e {
		content := sliceOffset(block, utf16LE, s, e)
		if content != "" {
			if isFullDoc {
				return content, true
			}
			return repairHTMLFragment(content), true
		}
	}
	// Fallback: the fragment markers.
	const startMarker = "<!--StartFragment-->"
	const endMarker = "<!--EndFragment-->"
	if i := strings.Index(text, startMarker); i >= 0 {
		after := i + len(startMarker)
		if j := strings.Index(text[after:], endMarker); j >= 0 {
			return repairHTMLFragment(text[after : after+j]), true
		}
	}
	// Last resort: strip header lines from a block that still contains "Version:".
	if strings.Contains(text, "Version:") {
		var out []string
		inHeader := true
		for _, line := range strings.Split(text, "\n") {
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
		cleaned := strings.TrimSpace(strings.Join(out, "\n"))
		if cleaned != "" {
			return repairHTMLFragment(cleaned), true
		}
	}
	return "", false
}

func detectUTF16LE(data []byte) bool {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		return true
	}
	return len(data) >= 4 && data[1] == 0 && data[3] == 0
}

func decodeUTF16LE(data []byte) []byte {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		data = data[2:]
	}
	n := len(data) / 2
	units := make([]uint16, n)
	for i := 0; i < n; i++ {
		units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
	}
	return []byte(string(utf16.Decode(units)))
}

// offset finds "Key:" and parses its digit value; nil when absent or not a
// number.
func offset(text, key string) *int {
	i := strings.Index(text, key)
	if i < 0 {
		return nil
	}
	rest := text[i+len(key):]
	var b strings.Builder
	for _, r := range rest {
		if (r >= '0' && r <= '9') || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			b.WriteRune(r)
			continue
		}
		break
	}
	n, err := strconv.Atoi(strings.TrimSpace(b.String()))
	if err != nil {
		return nil
	}
	return &n
}

// sliceOffset cuts block[s:e]; the offsets count bytes of the ORIGINAL block
// (Rust's raw.get(s..e) on the original bytes). A UTF-16 block whose span
// splits a character yields "" and the caller falls back to the markers.
func sliceOffset(block []byte, utf16LE bool, s, e int) string {
	if e > len(block) || s < 0 {
		return ""
	}
	span := block[s:e]
	if utf16LE {
		if s%2 != 0 || e%2 != 0 {
			return ""
		}
		return string(decodeUTF16LE(append([]byte{}, span...)))
	}
	return string(span)
}

// repairHTMLFragment fixes the broken HTML XClip sees from some producers: a
// fragment whose first tag lost its opening bracket ("table border=0 ..."
// instead of "<table border=0 ...").
func repairHTMLFragment(fragment string) string {
	trimmed := strings.TrimSpace(fragment)
	if trimmed == "" || trimmed[0] == '<' {
		return fragment
	}
	if i := strings.IndexAny(trimmed, " >"); i > 0 && isTagNamePrefix(trimmed[:i]) {
		return "<" + fragment
	}
	return fragment
}

func isTagNamePrefix(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == ':':
		default:
			return i == 0
		}
	}
	return true
}
