package uiapp

import (
	"testing"
)

func TestSoundVolumeFromSetting(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"1.0", 1.0},
		{"0.5", 0.5},
		{"80", 0.8},  // legacy 0-100 percentage
		{"100", 1.0}, // legacy full
		{"0", 0.0},
		{"", 1.0},    // empty → default
		{"abc", 1.0}, // unparseable → default
		{"-5", 0.0},  // clamped at 0
		{"250", 1.0}, // >100 clamped to 100 then /100
	}
	for _, c := range cases {
		if got := soundVolumeFromSetting(c.in); got != c.want {
			t.Errorf("soundVolumeFromSetting(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestPlaySoundRespectsSwitches(t *testing.T) {
	// Inject a recording sounder.
	var played []int
	oldPlay := playSound
	t.Cleanup(func() { playSound = oldPlay })
	playSound = func(s soundArg) error { played = append(played, int(s)); return nil }

	mk := func(enabled, paste bool, vol float64) *App {
		a := &App{}
		a.settings = &Settings{SoundEnabled: enabled, SoundPasteEnabled: paste, SoundVolume: vol}
		return a
	}

	// Master switch off → nothing.
	played = nil
	mk(false, true, 1.0).playCopySound()
	mk(false, true, 1.0).playPasteSound()
	if len(played) != 0 {
		t.Fatalf("master off played %v", played)
	}

	// Volume 0 → nothing.
	played = nil
	mk(true, true, 0).playCopySound()
	mk(true, true, 0).playPasteSound()
	if len(played) != 0 {
		t.Fatalf("volume 0 played %v", played)
	}

	// Paste switch off → copy plays, paste doesn't.
	played = nil
	mk(true, false, 1.0).playCopySound()
	mk(true, false, 1.0).playPasteSound()
	if len(played) != 1 {
		t.Fatalf("paste off: played %v, want one (copy)", played)
	}

	// Both on → both play.
	played = nil
	mk(true, true, 0.5).playCopySound()
	mk(true, true, 0.5).playPasteSound()
	if len(played) != 2 {
		t.Fatalf("both on: played %v, want two", played)
	}
}

func TestSoundSettingsPersist(t *testing.T) {
	s := openTmpStore(t)
	st := LoadSettings(s)
	if !st.SoundEnabled || !st.SoundPasteEnabled || st.SoundVolume != 1.0 {
		t.Fatalf("defaults: enabled=%v paste=%v vol=%v", st.SoundEnabled, st.SoundPasteEnabled, st.SoundVolume)
	}
	st.SoundEnabled = false
	st.SoundPasteEnabled = false
	st.SoundVolume = 0.3
	st.Save(s)
	back := LoadSettings(s)
	if back.SoundEnabled || back.SoundPasteEnabled || back.SoundVolume != 0.3 {
		t.Fatalf("round-trip: enabled=%v paste=%v vol=%v", back.SoundEnabled, back.SoundPasteEnabled, back.SoundVolume)
	}
	// Legacy percentage in the store reads as 0-1.
	_ = s.SettingSet("app.sound_volume", "80")
	if v := soundVolumeFromSetting("80"); v != 0.8 {
		t.Fatalf("legacy 80 = %v", v)
	}
}
