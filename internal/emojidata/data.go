// Package emojidata is the built-in emoji library: grouped emojis and their
// names in three languages, ported from tiez-clipboard's public/emoji-data.json
// and src/features/emoji/lib/emojiNames.ts.
package emojidata

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed emoji-data.json
var emojiDataJSON []byte

// Group is one named row of emojis.
type Group struct {
	Name   string   `json:"name"`
	Emojis []string `json:"emojis"`
}

type emojiFile struct {
	Version int     `json:"version"`
	Groups  []Group `json:"groups"`
}

var data emojiFile

func init() {
	if err := json.Unmarshal(emojiDataJSON, &data); err != nil {
		panic("emojidata: " + err.Error())
	}
}

// Groups returns the emoji groups in display order.
func Groups() []Group { return data.Groups }

// Total is how many emojis the library holds (deduplicated across groups).
func Total() int {
	seen := map[string]bool{}
	for _, g := range data.Groups {
		for _, e := range g.Emojis {
			seen[e] = true
		}
	}
	return len(seen)
}

// Name returns an emoji's name in a locale: index 0 zh, 1 zh-TW, 2 en.
// Unknown emojis return "".
func Name(emoji string, localeIndex int) string {
	names, ok := emojiNames[emoji]
	if !ok {
		return ""
	}
	if localeIndex < 0 || localeIndex > 2 {
		localeIndex = 0
	}
	return names[localeIndex]
}

// LocaleIndex maps an i18n locale to the names array index.
func LocaleIndex(locale string) int {
	switch strings.ToLower(locale) {
	case "en":
		return 2
	case "tw", "zh-tw":
		return 1
	default:
		return 0
	}
}
