package uiapp

import (
	"testing"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

// TestPrivacyKindsFollowTheMasterSwitch: the six type switches and the rules
// box do nothing while 隐藏敏感内容 is off, so they are inert (and dimmed)
// until it is on. Turning the master switch on must make them live again, and
// the edits must survive a re-open.
func TestPrivacyKindsFollowTheMasterSwitch(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	d := openSettingsOn(t, m, settingsTabPrivacy, 6000)

	// Master off (the fresh-install default): a type switch must not change
	// anything.
	before := len(st.PrivacyKinds)
	if !clickHit(t, d, i18n.T("privacy_kind_url")) {
		t.Fatal("url kind switch missing")
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(st.PrivacyKinds) != before {
		t.Fatalf("an inert switch still edited the list: %v", st.PrivacyKinds)
	}

	// Master on: the same click now takes effect.
	if !clickHit(t, d, i18n.T("privacy_protection")) {
		t.Fatal("privacy master switch missing")
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if !clickHit(t, d, i18n.T("privacy_kind_url")) {
		t.Fatal("url kind switch missing after enabling")
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if !containsKind(st.PrivacyKinds, "url") {
		t.Fatalf("url did not turn on once the master switch was on: %v", st.PrivacyKinds)
	}

	// And it survives a re-open (the model rebuilt over the reloaded settings).
	m.persist()
	reloaded := LoadSettings(s)
	m2 := NewSettingsModel(s, reloaded)
	m2.Rebase()
	if !containsKind(reloaded.PrivacyKinds, "url") {
		t.Fatalf("url lost across a re-open: %v", reloaded.PrivacyKinds)
	}
	if v, ok := m2.kindOn["url"]; ok && !*v {
		t.Fatal("the re-opened switch reads off while the store says on")
	}
}

func containsKind(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
