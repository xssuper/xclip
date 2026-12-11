package clipops

import (
	"regexp"
	"strings"
	"unicode"
)

// SensitiveInfo is the privacy-protection configuration the pipeline reads
// (XClip's app.privacy_protection* settings).
type SensitiveInfo struct {
	Enabled     bool
	Kinds       []string // url/phone/idcard/email/secret/password
	CustomRules []string // user regexes, each tried independently
}

var (
	sensitivePhoneRe  = regexp.MustCompile(`(?:\+?86)?[-\s(]*1[3-9]\d{1}[-\s)]*\d{4}[-\s]*\d{4}`)
	sensitiveIDCardRe = regexp.MustCompile(`\b[1-9]\d{5}[1-9]\d{3}((0\d)|(1[0-2]))(([0|1|2]\d)|3[0-1])\d{3}([0-9Xx])\b`)
	sensitiveEmailRe  = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)
	sensitiveSecretRe = regexp.MustCompile(`(?i)((?:sk|pk|ghp|gho|github_pat|AIza|AKIA|ya29)[-_][\w\-]{20,}|(?:password|secret|api[_-]?key|access[_-]?key|token|bearer)[\s:=]+[\w\-]{16,})`)
	sensitiveURLRe    = regexp.MustCompile(`(?i)(?:[a-zA-Z][a-zA-Z0-9+\-.]*://|www\.)\S+`)
)

// ContainsSensitiveInfo reports whether text carries any enabled sensitive
// kind, ported from utils.rs contains_sensitive_info: texts over 5000 bytes
// and data: URLs skip detection entirely; the password kind needs 8–64
// characters with no whitespace and all four character classes.
func ContainsSensitiveInfo(text string, cfg SensitiveInfo) bool {
	if !cfg.Enabled {
		return false
	}
	if len(text) > 5000 || strings.HasPrefix(text, "data:") {
		return false
	}
	has := func(kind string) bool {
		for _, k := range cfg.Kinds {
			if k == kind {
				return true
			}
		}
		return false
	}
	if has("url") && sensitiveURLRe.MatchString(text) {
		return true
	}
	if has("phone") && sensitivePhoneRe.MatchString(text) {
		return true
	}
	if has("idcard") && sensitiveIDCardRe.MatchString(text) {
		return true
	}
	if has("email") && sensitiveEmailRe.MatchString(text) {
		return true
	}
	if has("secret") && sensitiveSecretRe.MatchString(text) {
		return true
	}
	if has("password") && looksLikePassword(text) {
		return true
	}
	for _, rule := range cfg.CustomRules {
		if re, err := regexp.Compile(rule); err == nil && re.MatchString(text) {
			return true
		}
	}
	return false
}

// looksLikePassword is the XClip password heuristic: 8–64 characters, no
// spaces or newlines, upper + lower + digit + special all present.
func looksLikePassword(text string) bool {
	// 8–64 CHARACTERS (runes): counting bytes rejected a 30-character Chinese
	// password (90 bytes) the comment says is fine.
	runes := []rune(text)
	if len(runes) < 8 || len(runes) > 64 {
		return false
	}
	var upper, lower, digit, special bool
	for _, r := range runes {
		switch {
		case unicode.IsSpace(r):
			// Whitespace of ANY kind disqualifies (the old check missed tab).
			return false
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= '0' && r <= '9':
			digit = true
		case r < unicode.MaxASCII && (!unicode.IsLetter(r) && !unicode.IsDigit(r)):
			// "Special" is ASCII punctuation only: every CJK rune used to count
			// as one, so a pure Chinese+digit string read as a password.
			special = true
		}
	}
	return upper && lower && digit && special
}
