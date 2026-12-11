package uiapp

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
)

// AboutModel is the 关于 window (P5): the running version, the project links
// (opened in the browser), and reset-defaults (clearing settings while keeping
// the copy records — XClip's SettingsAbout).
type AboutModel struct {
	// Version is the running version string.
	Version string
	// OnReset clears the settings back to defaults (the app wires it).
	OnReset func()
	// OnClose closes the window.
	OnClose func()
}

// Page implements app.Page.
func (m *AboutModel) Page(c ui.C) {
	ui.Text(c, i18n.T("about_version")).Muted().FontSize(12)
	ui.Text(c, m.Version).Weight(gfx.WeightMedium)
	ui.Text(c, " ").Muted().FontSize(6)

	// Links (opened in the browser).
	ui.Text(c, i18n.T("about_links")).Muted().FontSize(12)
	if ui.Button(c, i18n.T("official_website")).Ghost().Clicked() {
		_ = app.OpenURL("https://xclip.name666.top/")
	}
	if ui.Button(c, "GitHub").Ghost().Clicked() {
		_ = app.OpenURL("https://github.com/jimuzhe/tiez-clipboard")
	}
	if ui.Button(c, i18n.T("feedback")).Ghost().Clicked() {
		_ = app.OpenURL("mailto:xclip@name666.top")
	}
	ui.Text(c, " ").Muted().FontSize(10)

	// Reset defaults.
	ui.Text(c, i18n.T("about_reset_desc")).Muted().FontSize(12)
	if ui.Button(c, i18n.T("reset_defaults")).Outline().Clicked() {
		if m.OnReset != nil {
			m.OnReset()
		}
	}
}

// AboutSize is the about window's fixed size.
var AboutSize = app.Config{Title: "", Width: 480, Height: 420}

// openAbout shows the about window.
func (a *App) openAbout() {
	cfg := AboutSize
	cfg.Title = i18n.T("settings_about")
	m := &AboutModel{Version: a.Version(), OnReset: func() { a.resetSettings() }}
	_, err := ui.OpenWindow(a.app, cfg, ui.PageConfig{View: m.Page})
	if err != nil {
		return
	}
	a.invalidate()
}

// resetSettings clears the settings back to XClip's defaults and persists them,
// keeping the copy records (the entries are untouched — XClip's
// about_reset_desc: 恢复默认设置，保留复制记录).
func (a *App) resetSettings() {
	st := LoadSettings(a.Store)
	resetDefaults(st)
	st.Save(a.Store)
	if a.settingsModel != nil {
		a.settingsModel.Store = st
	}
	a.invalidate()
}

// resetDefaults writes each default value into st (the same values
// LoadSettings falls back to).
func resetDefaults(st *Settings) {
	st.Language = "zh"
	st.OpenHotkey = defaultOpenHotkey
	st.SearchHotkey = defaultSearchHotkey
	st.Autostart = false
	st.Dedup = true
	st.Persistence = true
	st.MaxHistory = defaultMaxHistory
	st.AutoPaste = false
	st.SplitView = false
	st.DeleteAfterPaste = false
	st.MoveToTopAfterPaste = false
	st.ClickCopyOnly = false
	st.PrivacyProtection = true
	st.PrivacyKinds = []string{"phone", "idcard", "email", "secret"}
	st.PrivacyCustomRules = nil
	st.SequentialMode = true
	st.SequentialHotkey = defaultSequentialHotkey
	st.PlainPasteHotkey = defaultPlainPasteHotkey
	st.QuickPasteModifier = defaultQuickPasteModifier
	st.ArrowKeySelection = true
	st.CaptureFiles = true
	st.CaptureRichText = true
	st.EmojiFavorites = nil
}
