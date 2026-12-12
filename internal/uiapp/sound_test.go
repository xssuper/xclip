package uiapp

import (
	"testing"
)

func TestPlaySoundRespectsSwitches(t *testing.T) {
	// Inject a recording sounder.
	var played []int
	oldPlay := playSound
	t.Cleanup(func() { playSound = oldPlay })
	playSound = func(s soundArg) error { played = append(played, int(s)); return nil }

	// Each switch gates exactly its own sound: neither needs the other, so
	// "no sound at all" is what turning both off says (which is all a mute
	// switch would have added, and the volume it drove changed nothing).
	mk := func(enabled, paste bool) *App {
		a := &App{}
		a.settings = &Settings{SoundEnabled: enabled, SoundPasteEnabled: paste}
		return a
	}

	// Copy off → the copy sound is silent, the paste sound still plays.
	played = nil
	mk(false, true).playCopySound()
	mk(false, true).playPasteSound()
	if len(played) != 1 {
		t.Fatalf("copy off: played %v, want one (paste)", played)
	}

	// Paste off → the paste sound is silent, the copy sound still plays.
	played = nil
	mk(true, false).playCopySound()
	mk(true, false).playPasteSound()
	if len(played) != 1 {
		t.Fatalf("paste off: played %v, want one (copy)", played)
	}

	// Both on → both play; both off → nothing.
	played = nil
	mk(true, true).playCopySound()
	mk(true, true).playPasteSound()
	if len(played) != 2 {
		t.Fatalf("both on: played %v, want two", played)
	}
	played = nil
	mk(false, false).playCopySound()
	mk(false, false).playPasteSound()
	if len(played) != 0 {
		t.Fatalf("both off played %v", played)
	}
}

func TestSoundSettingsPersist(t *testing.T) {
	s := openTmpStore(t)
	st := LoadSettings(s)
	if !st.SoundEnabled || !st.SoundPasteEnabled {
		t.Fatalf("defaults: copy=%v paste=%v, want both on", st.SoundEnabled, st.SoundPasteEnabled)
	}
	st.SoundEnabled = false
	st.SoundPasteEnabled = true
	st.Save(s)
	back := LoadSettings(s)
	if back.SoundEnabled || !back.SoundPasteEnabled {
		t.Fatalf("round-trip: copy=%v paste=%v", back.SoundEnabled, back.SoundPasteEnabled)
	}
	// A legacy volume row is ignored: the platform sound has no volume.
	_ = s.SettingSet("app.sound_volume", "80")
	if back := LoadSettings(s); back.SoundEnabled || !back.SoundPasteEnabled {
		t.Fatalf("the legacy row changed the switches: copy=%v paste=%v", back.SoundEnabled, back.SoundPasteEnabled)
	}
}
