package uiapp

import (
	"strings"
	"testing"

	"tiez/internal/store"
)

func TestProbeCustomRulesComma(t *testing.T) {
	s, _ := store.Open("")
	st := LoadSettings(s)
	st.PrivacyCustomRules = []string{`\d{2,4}`, `[a,b]+`}
	st.Save(s)
	back := LoadSettings(s)
	t.Logf("rules round-trip: %v -> %q", st.PrivacyCustomRules, strings.Join(back.PrivacyCustomRules, " | "))
}
