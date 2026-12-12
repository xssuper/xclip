package uiapp

import (
	"github.com/vivaui/viva/app"
)

// soundArg is the sound identifier playCopySound/playPasteSound pass to the
// injected player; tests record it. In production it is always app.SoundDefault
// (Windows maps it to MessageBeep); keeping the parameter lets a test assert
// "a sound was played" without a real audio device.
type soundArg = app.SystemSound

// playSound is the sound player, a package variable so tests inject a
// recorder (the real one is app.PlaySystemSound, which on Windows is
// MessageBeep — no bundled wav, no audio dependency).
var playSound = func(s soundArg) error { return app.PlaySystemSound(s) }

// playCopySound plays the copy feedback when its own switch is on (XClip's
// play_ui_sound("copy")). The two sound switches are independent: each gates
// exactly the sound it names, so neither needs the other and a third "mute"
// switch would only repeat what turning both off already says.
func (a *App) playCopySound() {
	if a.settings == nil || !a.settings.SoundEnabled {
		return
	}
	_ = playSound(app.SoundDefault)
}

// playPasteSound plays the paste feedback when its own switch is on (XClip's
// play_ui_sound("paste"), gated by app.sound_paste_enabled).
func (a *App) playPasteSound() {
	if a.settings == nil || !a.settings.SoundPasteEnabled {
		return
	}
	_ = playSound(app.SoundDefault)
}
