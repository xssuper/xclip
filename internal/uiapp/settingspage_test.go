package uiapp

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/i18n"
	"tiez/internal/store"
)

func openSettingsPage(t *testing.T, m *SettingsModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "设置", Width: 640, Height: 560}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func TestSettingsPageRenders(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsPage(t, m)
	snap := driver.Snapshot()
	joined := strings.Join(labelValues(snap), "|")
	for _, want := range []string{
		i18n.T("general_settings"),
		i18n.T("language"),
		i18n.T("autostart"),
		i18n.T("merge_duplicates"),
		i18n.T("persistent_storage"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("settings page missing %q (have %s)", want, joined)
		}
	}
}

func TestAutostartToggle(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	// Wire the autostart side effect the way the app does.
	m.OnAutostart = func(enabled bool) { autostartCalls = append(autostartCalls, enabled) }
	autostartCalls = nil
	driver := openSettingsPage(t, m)
	// Click the autostart switch: find its hit by label.
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == i18n.T("autostart") && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(autostartCalls) == 0 {
		t.Fatal("autostart toggle did not fire")
	}
	if !st.Autostart {
		t.Fatal("autostart setting not flipped")
	}
	// Persisted.
	back := LoadSettings(s)
	if !back.Autostart {
		t.Fatal("autostart not saved")
	}
}

var autostartCalls []bool

func TestSettingsPageLanguageSwitch(t *testing.T) {
	defer i18n.Set(i18n.ZH)
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	driver := openSettingsPage(t, m)
	// The language Select is the first hit (its value shows as a label);
	// click it open, then click "English" in the open list.
	hits := driver.Snapshot().Hits
	if len(hits) == 0 {
		t.Fatal("no hits")
	}
	b := hits[0].Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	opened := false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "English" && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			opened = true
			break
		}
	}
	if !opened {
		t.Fatal("English option not reachable")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if st.Language != "en" {
		t.Fatalf("language = %q, want en", st.Language)
	}
	if i18n.Current() != i18n.EN {
		t.Fatalf("i18n current = %q", i18n.Current())
	}
	if got := i18n.T("settings"); got != "Settings" {
		t.Fatalf("T(settings) after switch = %q", got)
	}
}

func labelValues(snap app.Snapshot) []string {
	out := make([]string, 0, len(snap.Labels))
	for _, l := range snap.Labels {
		out = append(out, l.Value)
	}
	return out
}
