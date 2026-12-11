package uiapp

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
)

func openAboutPage(t *testing.T, m *AboutModel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "关于", Width: 480, Height: 420}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

func TestAboutRenders(t *testing.T) {
	m := AboutModel{Version: "v0.1.0"}
	driver := openAboutPage(t, &m)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	snap := driver.Snapshot()
	hitLabelsList := hitLabels(snap)
	labelTexts := make([]string, 0, len(snap.Labels))
	for _, l := range snap.Labels {
		labelTexts = append(labelTexts, l.Value)
	}
	allText := strings.Join(append(append([]string{}, labelTexts...), hitLabelsList...), " ")
	// The version is shown (a label, not a hit).
	if !strings.Contains(allText, "v0.1.0") {
		t.Fatalf("version not shown; text=%q", allText)
	}
	// The links section is present (its title is a label).
	found := false
	for _, l := range labelTexts {
		if l == i18n.T("about_links") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("about_links missing; labels=%q", labelTexts)
	}
	// The reset-defaults button is present (a hit).
	if !strings.Contains(strings.Join(hitLabelsList, " "), i18n.T("reset_defaults")) {
		t.Fatalf("reset button missing; hits=%q", hitLabelsList)
	}
}

func TestAboutReset(t *testing.T) {
	called := false
	m := AboutModel{Version: "v0.1.0", OnReset: func() { called = true }}
	driver := openAboutPage(t, &m)
	driver.Paint()
	clicked := false
	for _, h := range driver.Snapshot().Hits {
		if strings.HasPrefix(h.Label, i18n.T("reset_defaults")) {
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatalf("reset button not found; labels=%q", hitLabels(driver.Snapshot()))
	}
	clickLabel(t, driver, i18n.T("reset_defaults"))
	if !called {
		t.Fatal("reset not called")
	}
}
