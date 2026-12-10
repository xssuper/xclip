package uiapp

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/store"
)

// P1: settings privacy switch — does the click persist? (declared-snapshot pattern)
func TestProbePrivacySwitchPersist(t *testing.T) {
	s, _ := store.Open("")
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Title: "S", Width: 640, Height: 2400}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	privacyLabel := "隐藏敏感内容"
	for _, hit := range d.Snapshot().Hits {
		if hit.Label == privacyLabel && !hit.IsLabel {
			_ = d.Click(hit.Bounds.X+float32(hit.Bounds.Width)/2, hit.Bounds.Y+float32(hit.Bounds.Height)/2)
			break
		}
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	t.Logf("PrivacyProtection model after click = %v", m.Store.PrivacyProtection)
	back := LoadSettings(s)
	t.Logf("PrivacyProtection persisted = %v", back.PrivacyProtection)
}

// P2: emoji button click — does insert fire, and does the clipboard write?
func TestProbeEmojiClickPaste(t *testing.T) {
	s, _ := store.Open("")
	m := NewEmojiPanelModel(s, t.TempDir())
	var got string
	m.Paste = func(content string) error { got = content; return nil }
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Title: "E", Width: 560, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, hit := range d.Snapshot().Hits {
		if hit.Label == "😀" && !hit.IsLabel {
			_ = d.Click(hit.Bounds.X+float32(hit.Bounds.Width)/2, hit.Bounds.Y+float32(hit.Bounds.Height)/2)
			break
		}
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	t.Logf("emoji insert got = %q", got)
}
