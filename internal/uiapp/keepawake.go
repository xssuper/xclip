package uiapp

import (
	"github.com/vivaui/viva/app"
)

// preventSleep is the sleep-prevention entry point, a package variable so
// tests inject a recorder (the real one is app.PreventSleep, which on Windows
// calls SetThreadExecutionState; it errors on a platform without it).
var preventSleep = app.PreventSleep

// holdAwake keeps the machine awake while a long operation runs (a sync
// cycle, an export/import), reference-counted so overlapping holders share
// one PreventSleep call and the last release ends it (XClip's iowatcher sleep
// prevention). A platform without sleep prevention, or an error, degrades to
// a no-op: the operation runs, the machine may sleep.
//
// The returned function releases this holder; it is safe to call once.
func (a *App) holdAwake(reason string) func() {
	a.awakeMu.Lock()
	a.awakeCount++
	first := a.awakeCount == 1
	if first {
		a.awakeHold = nil
	}
	a.awakeMu.Unlock()
	if !first {
		return func() { a.releaseAwake() }
	}
	release, err := preventSleep(reason)
	// Publish the handle AND check the count under one lock: a release that
	// lands while preventSleep is in flight used to be lost — the count hit 0
	// with awakeHold still nil, so releaseAwake had nothing to release and the
	// handle written a moment later kept the machine awake until exit.
	a.awakeMu.Lock()
	if err == nil && release != nil {
		a.awakeHold = release
	} else {
		// Degrade to a no-op, but keep the count consistent so a later
		// holder still tries once.
		a.awakeHold = nil
	}
	stale := a.awakeCount == 0
	a.awakeMu.Unlock()
	if stale {
		// Everyone let go while we were acquiring: drop it at once.
		a.releaseAwake()
	}
	return func() { a.releaseAwake() }
}

// releaseAwake decrements the hold count and ends the sleep prevention when
// the last holder lets go.
func (a *App) releaseAwake() {
	a.awakeMu.Lock()
	if a.awakeCount > 0 {
		a.awakeCount--
	}
	last := a.awakeCount == 0
	release := a.awakeHold
	if last {
		a.awakeHold = nil
	}
	a.awakeMu.Unlock()
	if last && release != nil {
		release()
	}
}

// holdSyncAwake takes the sync cycle's sleep-prevention hold, once. The
// engine's status callback runs on the engine's goroutine while wireNetwork and
// quit run on the UI thread, so awakeSyncMu guards the slot; holdAwake's own
// awakeMu is a different lock, so taking it here cannot deadlock.
func (a *App) holdSyncAwake() {
	a.awakeSyncMu.Lock()
	defer a.awakeSyncMu.Unlock()
	if a.awakeSync != nil {
		return
	}
	a.awakeSync = a.holdAwake("sync")
}

// releaseSyncAwake lets the sync cycle's hold go (a no-op when none is held).
func (a *App) releaseSyncAwake() {
	a.awakeSyncMu.Lock()
	release := a.awakeSync
	a.awakeSync = nil
	a.awakeSyncMu.Unlock()
	if release != nil {
		release()
	}
}
