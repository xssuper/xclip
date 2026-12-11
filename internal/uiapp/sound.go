package uiapp

import (
	"strconv"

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

// playCopySound plays the copy feedback when the master switch and the volume
// allow it (XClip's play_ui_sound("copy")).
func (a *App) playCopySound() {
	if a.settings == nil || !a.settings.SoundEnabled || a.settings.SoundVolume <= 0 {
		return
	}
	_ = playSound(app.SoundDefault)
}

// playPasteSound plays the paste feedback when the master switch, the paste
// switch and the volume allow it (XClip's play_ui_sound("paste"), gated by
// app.sound_paste_enabled).
func (a *App) playPasteSound() {
	if a.settings == nil || !a.settings.SoundEnabled || !a.settings.SoundPasteEnabled || a.settings.SoundVolume <= 0 {
		return
	}
	_ = playSound(app.SoundDefault)
}

// soundVolumeFromSetting reads app.sound_volume as 0-1: a value above 1 is an
// old 0-100 percentage (XClip's sound_volume_from_setting, database.rs). Empty
// or unparseable falls back to full volume; the result is clamped to [0,1].
func soundVolumeFromSetting(value string) float64 {
	v, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 1.0
	}
	if v != v { // NaN
		return 1.0
	}
	if v > 1.0 {
		if v > 100.0 {
			v = 100.0
		}
		v = v / 100.0
	}
	if v < 0 {
		return 0
	}
	return v
}
