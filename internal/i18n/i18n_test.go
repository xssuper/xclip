package i18n

import (
	"regexp"
	"testing"
)

func TestFallbackToZh(t *testing.T) {
	Set(ZH)
	// A key present in zh: T returns it.
	if got := T("settings"); got != "设置" {
		t.Fatalf("zh settings = %q", got)
	}
	Set(EN)
	// en has its own value.
	if got := T("settings"); got != "Settings" {
		t.Fatalf("en settings = %q", got)
	}
}

func TestMissingKeyReturnsKey(t *testing.T) {
	Set(ZH)
	if got := T("no_such_key_xyz"); got != "no_such_key_xyz" {
		t.Fatalf("missing key = %q", got)
	}
}

func TestSwitchLocale(t *testing.T) {
	defer Set(ZH)
	Set(TW)
	if Current() != TW {
		t.Fatalf("Current = %q", Current())
	}
	if got := T("settings"); got != "設定" {
		t.Fatalf("tw settings = %q", got)
	}
	// Unknown locale is ignored.
	Set(Locale("fr"))
	if Current() != TW {
		t.Fatalf("unknown locale changed current: %q", Current())
	}
}

func TestP1KeysPresent(t *testing.T) {
	p1 := []string{
		"settings", "app_name", "clear_history", "search_placeholder", "hide",
		"tray_open", "tray_settings", "tray_quit", "tray_tooltip",
		"clear_confirm_title", "clear_confirm_message", "clear_confirm_action",
		"copied_to_clipboard", "pinned", "unpin", "pin", "delete", "copy", "cancel", "confirm",
		"no_items", "loading", "load_more", "ft_today", "ft_yesterday",
		"general_settings", "clipboard_settings", "autostart", "persistent_storage",
		"merge_duplicates", "delete_after_paste", "language", "visual_theme",
		"global_hotkey", "search_hotkey_label", "detail_note", "add_tag", "tag_manager",
		"all_types", "type_text", "type_image", "error", "retry", "ok",
	}
	for _, lang := range []Locale{ZH, EN, TW} {
		pack := packs[lang]
		for _, k := range p1 {
			if _, ok := pack[k]; !ok {
				t.Fatalf("%s missing key %q", lang, k)
			}
		}
	}
}

func TestKeySetsIdentical(t *testing.T) {
	zh, en, tw := Keys(ZH), Keys(EN), Keys(TW)
	if len(zh) != len(en) || len(en) != len(tw) {
		t.Fatalf("key counts differ: zh=%d en=%d tw=%d", len(zh), len(en), len(tw))
	}
	set := func(ks []string) map[string]bool {
		m := make(map[string]bool, len(ks))
		for _, k := range ks {
			m[k] = true
		}
		return m
	}
	men, mtw := set(en), set(tw)
	for _, k := range zh {
		if !men[k] || !mtw[k] {
			t.Fatalf("key %q missing outside zh", k)
		}
	}
	if len(zh) < 900 {
		t.Fatalf("only %d keys; XClip has 907 per locale", len(zh))
	}
	// A key whose {placeholders} differ between languages renders a message
	// with a missing or extra substitution — the key sets alone do not catch it.
	ph := func(v string) map[string]bool {
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`\{[a-z0-9_]+\}`).FindAllString(v, -1) {
			out[m] = true
		}
		return out
	}
	for _, k := range zh {
		base := ph(packs[ZH][k])
		if len(base) == 0 {
			continue
		}
		for _, other := range []struct {
			locale Locale
			table  map[string]string
		}{{EN, packs[EN]}, {TW, packs[TW]}} {
			if got := ph(other.table[k]); len(got) != len(base) {
				for p := range base {
					if !got[p] {
						t.Fatalf("key %q: %s lost the %s placeholder", k, other.locale, p)
					}
				}
			}
		}
	}
}

func TestTrayLabelsMatchXClip(t *testing.T) {
	// tray.rs Labels, verbatim.
	cases := map[Locale]map[string]string{
		ZH: {"tray_open": "打开 XClip", "tray_quit": "退出 XClip", "tray_settings": "设置…", "tray_help": "使用帮助"},
		EN: {"tray_open": "Open XClip", "tray_quit": "Quit XClip", "tray_settings": "Settings…", "tray_help": "Help"},
		TW: {"tray_open": "打開 XClip", "tray_quit": "結束 XClip", "tray_settings": "設定…", "tray_help": "使用說明"},
	}
	for lang, want := range cases {
		Set(lang)
		for k, v := range want {
			if got := T(k); got != v {
				t.Fatalf("%s %s = %q, want %q", lang, k, got, v)
			}
		}
	}
	Set(ZH)
}
