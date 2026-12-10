package uiapp

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/store"
)

// The custom-rules TextArea: focus it the way the note-editor test focuses
// (click the field box hit), then Type. The note editor works because the
// test sets m.Text directly. For the settings page, click the field by
// iterating hits and using the FIRST empty-label non-label hit AFTER
// scrolling is impossible — so instead give the field an id via a quick
// hack: re-declare with WithID through a wrapper page.
func TestProbeSettingsRulesField(t *testing.T) {
	s, _ := store.Open("")
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	// Wrap the page: declare the settings page then an extra WithID field is
	// not possible; instead drive the real one and click the second
	// empty-label hit (y=1110 is the textarea, y=102 is the language Select).
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Title: "S", Width: 640, Height: 2400}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	hits := d.Snapshot().Hits
	// Click the textarea (last empty-label hit), paint, THEN type.
	idx := -1
	for i, hit := range hits {
		if hit.Label == "" && !hit.IsLabel {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("no empty-label hits")
	}
	hit := hits[idx]
	if err := d.Click(hit.Bounds.X+float32(hit.Bounds.Width)/2, hit.Bounds.Y+float32(hit.Bounds.Height)/2); err != nil {
		t.Fatal(err)
	}
	if err := d.Paint(); err != nil { // let focus land
		t.Fatal(err)
	}
	if err := d.Type("\\d{6}"); err != nil {
		t.Logf("type after click+paint failed: %v", err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	t.Logf("rules in model: %q", m.Store.PrivacyCustomRules)
	m.persist()
	back := LoadSettings(s)
	t.Logf("rules persisted: %q", back.PrivacyCustomRules)
	// Clear the field on a later paint (what the settings page does to the
	// local `joined`): re-paint WITHOUT the textarea declared? It is always
	// declared. So instead: change the model directly and paint.
	m.Store.PrivacyCustomRules = nil
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	t.Logf("rules in model after paint with nil rules: %q", m.Store.PrivacyCustomRules)
}
