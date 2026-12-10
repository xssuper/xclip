package emojidata

import "testing"

func TestDataGroupsParse(t *testing.T) {
	groups := Groups()
	if len(groups) == 0 {
		t.Fatal("no groups")
	}
	if groups[0].Name != "常用" {
		t.Fatalf("first group = %q, want 常用", groups[0].Name)
	}
	if len(groups[0].Emojis) == 0 {
		t.Fatal("first group empty")
	}
	if Total() < 300 {
		t.Fatalf("Total = %d, want 300+", Total())
	}
}

func TestEmojiNameLookup(t *testing.T) {
	if got := Name("😀", 0); got != "大笑" {
		t.Fatalf("zh name = %q", got)
	}
	if got := Name("😀", 2); got != "Grinning Face" {
		t.Fatalf("en name = %q", got)
	}
	if got := Name("😀", 1); got != "大笑" {
		t.Fatalf("tw name = %q", got)
	}
	if got := Name("🌀unknown", 0); got != "" {
		t.Fatalf("unknown name = %q", got)
	}
}

func TestLocaleIndex(t *testing.T) {
	cases := map[string]int{"zh": 0, "en": 2, "tw": 1, "ZH": 0, "EN": 2, "fr": 0}
	for locale, want := range cases {
		if got := LocaleIndex(locale); got != want {
			t.Errorf("LocaleIndex(%q) = %d, want %d", locale, got, want)
		}
	}
}
