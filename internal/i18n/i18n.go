// Package i18n is the three-language string table (zh/en/tw), ported from
// tiez-clipboard's src/locales.ts (929 keys per language, identical key sets)
// plus the tray labels from src-tauri/src/app/tray.rs.
//
// T(key) looks up the current locale's pack, falling back to zh, then to the
// key itself — a missing key never panics and never renders empty.
package i18n

import "sync"

// Locale is one of the three supported languages.
type Locale string

// The supported locales, matching XClip's Locale type ("zh" | "en" | "tw").
const (
	ZH Locale = "zh"
	EN Locale = "en"
	TW Locale = "tw"
)

var packs = map[Locale]map[string]string{
	ZH: packzh,
	EN: packen,
	TW: packtw,
}

var (
	mu      sync.RWMutex
	current Locale = ZH
)

// Set switches the current locale. An unknown locale is ignored (zh stays).
func Set(l Locale) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := packs[l]; ok {
		current = l
	}
}

// Current reports the current locale.
func Current() Locale {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// T translates key in the current locale: current pack, then zh, then the
// key itself.
func T(key string) string {
	mu.RLock()
	pack := packs[current]
	mu.RUnlock()
	if v, ok := pack[key]; ok {
		return v
	}
	if v, ok := packs[ZH][key]; ok {
		return v
	}
	return key
}

// Keys returns every key of a locale's pack (for tests and the language
// picker's completeness check).
func Keys(l Locale) []string {
	pack := packs[l]
	out := make([]string, 0, len(pack))
	for k := range pack {
		out = append(out, k)
	}
	return out
}
