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

	// Links (opened in the browser): the project's GitHub home and issues.
	ui.Text(c, i18n.T("about_links")).Muted().FontSize(12)
	if ui.Button(c, "GitHub").Ghost().Clicked() {
		_ = app.OpenURL("https://github.com/xssuper/xclip")
	}
	if ui.Button(c, i18n.T("feedback")).Ghost().Clicked() {
		_ = app.OpenURL("https://github.com/xssuper/xclip/issues")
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
	cfg.Icon = windowIcon()
	m := &AboutModel{Version: a.Version(), OnReset: func() { a.resetSettings() }}
	if a.aboutWindow != nil {
		a.aboutWindow.Show()
		return
	}
	cfg.OnCloseRequest = func(allow func()) { a.aboutWindow = nil; a.subWindowClose(allow) }
	// Every other window passes the app theme; without it viva falls back to
	// the SYSTEM appearance, so a manually dark app showed a light about box.
	win, err := ui.OpenWindow(a.app, cfg, ui.PageConfig{View: m.Page, Theme: a.theme})
	if err != nil {
		return
	}
	a.aboutWindow = win
	a.invalidate()
}

// resetSettings clears the settings back to XClip's defaults and persists them,
// keeping the copy records (the entries are untouched — XClip's
// about_reset_desc: 恢复默认设置，保留复制记录).
func (a *App) resetSettings() {
	st := LoadSettings(a.Store)
	resetDefaults(st)
	st.Save(a.Store)
	a.settings = st
	// The same finishing moves onSettingsSaved makes: without them App and the
	// main model keep reading the SUPERSEDED settings (capture/paste policies,
	// theme), the settings model replays every changed switch as a phantom
	// edit, and the hotkeys/theme/pipeline/network keep the old configuration.
	if a.settingsModel != nil {
		a.settingsModel.Store = st
		a.settingsModel.Rebase()
	}
	if a.main != nil {
		a.main.Settings = st
	}
	a.onSettingsSaved()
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
	// These three must match LoadSettings' fresh-install fallbacks, or
	// "restore defaults" produces something a NEW install never has.
	st.PrivacyProtection = false
	st.PrivacyKinds = []string{"phone", "idcard", "email", "secret"}
	st.PrivacyCustomRules = nil
	st.SequentialMode = false
	st.SequentialHotkey = defaultSequentialHotkey
	st.PlainPasteHotkey = defaultPlainPasteHotkey
	st.QuickPasteModifier = defaultQuickPasteModifier
	st.ArrowKeySelection = true
	st.CaptureFiles = true
	st.CaptureRichText = false
	st.EmojiFavorites = nil
}
