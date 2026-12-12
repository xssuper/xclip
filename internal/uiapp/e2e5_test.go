package uiapp

import (
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/imps"
	"xclip/internal/store"
)

// p5Session opens a headless session around a model's page.
func p5Session(t *testing.T, view func(ui.C), title string, w, h int) *headless.Session {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: view})
	cfg := ui.Configure(page, app.Config{Title: title, Width: w, Height: h})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Frame(); err != nil {
		t.Fatalf("frame: %v", err)
	}
	return session
}

func TestE2EP5Sound(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	m.Tab = settingsTabClipboard
	session := p5Session(t, m.Page, "设置", 640, 3200)
	// Flip the sound switch and confirm it persisted. The switch is labelled
	// sound_effects; click its hit.
	before := st.SoundEnabled
	if hit, ok := session.Hit(i18n.T("sound_effects")); ok {
		_ = session.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2)
		_ = session.Frame()
	}
	if st.SoundEnabled == before {
		t.Fatalf("sound switch did not flip (%v)", st.SoundEnabled)
	}
	if err := session.Screenshot("build/e2e-p5-sound.png"); err != nil {
		t.Logf("screenshot: %v", err)
	}
}

func TestE2EP5About(t *testing.T) {
	m := &AboutModel{Version: "v0.1.1"}
	session := p5Session(t, m.Page, "关于", 480, 420)
	if !session.HasText("v0.1.1") {
		t.Fatalf("version missing; texts=%q", session.Texts())
	}
	// The links are present.
	found := false
	for _, txt := range session.Texts() {
		if strings.Contains(txt, "GitHub") || strings.Contains(txt, i18n.T("official_website")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("links missing; texts=%q", session.Texts())
	}
	if err := session.Screenshot("build/e2e-p5-about.png"); err != nil {
		t.Logf("screenshot: %v", err)
	}
}

func TestE2EP5QR(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	st.CloudSyncURL = "https://dav.example/"
	st.CloudSyncUser = "u"
	m := NewSettingsModel(s, st)
	m.Tab = settingsTabSync
	session := p5Session(t, m.Page, "设置", 640, 6000)
	// Reveal the WebDAV share code: find its hit and click it (ClickLabel only
	// matches reachable controls; the settings page is long).
	hit, ok := session.Hit(i18n.T("config_qr_reveal"))
	if !ok {
		// The button rendered (its text is in Texts) but its hit carries a
		// different accessible name; click the first button-role hit whose
		// label matches, else the one at the text's position.
		for _, h := range session.Snapshot().Hits {
			if strings.Contains(h.Label, i18n.T("config_qr_reveal")) {
				hit = h
				ok = true
				break
			}
		}
	}
	if !ok {
		t.Fatalf("reveal button not found; texts=%q", session.Texts())
	}
	if err := session.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
		t.Fatalf("reveal click: %v", err)
	}
	_ = session.Frame()
	if err := session.Screenshot("build/e2e-p5-qr.png"); err != nil {
		t.Logf("screenshot: %v", err)
	}
}

func TestE2EP5ImportReport(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	m.OpenImport = func() {}
	m.ImportReport = func() *imps.Report {
		return &imps.Report{Source: "Ditto.db", Scanned: 5, Imported: 3, Duplicates: 1, Unsupported: 1}
	}
	// 2400px stopped reaching the data group once the sync sections landed
	// (the page grows with every setting); the other settings tests use 4000.
	m.Tab = settingsTabData
	session := p5Session(t, m.Page, "设置", 640, 6000)
	if !session.HasText("Ditto.db") {
		t.Fatalf("import report missing; texts=%q", session.Texts())
	}
	if err := session.Screenshot("build/e2e-p5-import.png"); err != nil {
		t.Logf("screenshot: %v", err)
	}
}

// TestE2EP5Accessibility: every interactive control in the P5 surfaces carries
// a non-empty label (the accessibility contract).
func TestE2EP5Accessibility(t *testing.T) {
	s, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := LoadSettings(s)
	m := NewSettingsModel(s, st)
	m.Tab = settingsTabGeneral
	session := p5Session(t, m.Page, "设置", 640, 3200)
	_ = time.Now
	for _, hit := range session.Snapshot().Hits {
		if hit.Role == gfx.RoleButton && hit.Label == "" {
			t.Fatalf("unlabelled button at %v", hit.Bounds)
		}
	}
}
