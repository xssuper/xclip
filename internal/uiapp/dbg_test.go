package uiapp

import (
	"testing"

	"tiez/internal/clipops"
	"tiez/internal/platwin"
	"tiez/internal/store"
)

func TestDbgNilQueuePanic(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open(dir + "/tiez.db")
	defer s.Close()
	fake := platwin.NewFake()
	p := fake.Platform()
	a := &App{Store: s, DataDir: dir, Plat: p}
	a.Pipeline = &clipops.Pipeline{Store: s, DataDir: dir, Dedup: true, Persistent: true}
	runHeadlessHost(t, a, Options{Platform: &p, DataDir: dir, NoStartupCapture: true})
	// The exact production path: the hotkey callback with a nil queue.
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Logf("PANIC confirmed on the production path: %v", r)
				return
			}
			t.Logf("no panic — the finding is stale")
		}()
		a.pasteNextSequential(true)
	}()
	_ = clipops.QuickPasteKeys
}
