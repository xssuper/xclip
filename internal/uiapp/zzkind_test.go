package uiapp

import (
	"testing"

	"xclip/internal/i18n"
	"xclip/internal/store"
)

// TestZZKindSwitchSurvivesRestart: the user turned 手机号 off, restarted, and
// found it back on. The store round-trip is already covered by
// TestPrivacyKindsPersist, so what is missing is the RESTART path: a fresh
// Settings model built from a reloaded Settings must show the switch off.
func TestZZKindSwitchSurvivesRestart(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsOn(t, m, settingsTabPrivacy, 6000)
	// The kind switches are inert while 隐藏敏感内容 is off.
	if !clickHit(t, driver, i18n.T("privacy_protection")) {
		t.Fatal("privacy master switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !clickHit(t, driver, i18n.T("privacy_kind_phone")) {
		t.Fatal("phone kind switch missing")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	// The save the settings page triggers (persist) is what a restart reads.
	m.persist()
	mid := LoadSettings(s)
	_ = mid

	// --- restart ---
	reloaded := LoadSettings(s)
	for _, k := range reloaded.PrivacyKinds {
		if k == "phone" {
			t.Fatalf("phone survived the reload: %v", reloaded.PrivacyKinds)
		}
	}
	m2 := NewSettingsModel(s, reloaded)
	if v, ok := m2.kindOn["phone"]; ok && *v {
		t.Fatalf("the switch reads on after a restart — it must be off")
	}
	// The path the bug lived on: the app REPLACES a.settings on save while the
	// settings model keeps editing the old object. Re-point + Rebase is what
	// App.onSettingsSaved now does; without it the re-opened window renders
	// the state the model seeded at construction — 手机号 back on.
	fresh := NewSettingsModel(s, LoadSettings(s))
	fresh.Store = reloaded
	fresh.Rebase()
	if v, ok := fresh.kindOn["phone"]; ok && *v {
		t.Fatal("Rebase left 手机号 on")
	}
	// And a kind that IS on must still read on after a rebase.
	fresh.Store.PrivacyKinds = append([]string{}, reloaded.PrivacyKinds...)
	fresh.Store.PrivacyKinds = append(fresh.Store.PrivacyKinds, "phone")
	fresh.Rebase()
	if v, ok := fresh.kindOn["phone"]; !ok || !*v {
		t.Fatalf("Rebase dropped an enabled kind (present=%v)", ok)
	}
}
