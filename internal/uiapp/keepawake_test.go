package uiapp

import (
	"testing"
)

func TestHoldAwakeRefCount(t *testing.T) {
	acquires, releases := 0, 0
	oldPrevent := preventSleep
	t.Cleanup(func() { preventSleep = oldPrevent })
	preventSleep = func(reason string) (func(), error) {
		acquires++
		return func() { releases++ }, nil
	}

	a := &App{}
	r1 := a.holdAwake("sync")
	r2 := a.holdAwake("sync")
	if acquires != 1 {
		t.Fatalf("two holds acquired %d times, want 1 (refcount)", acquires)
	}
	r1()
	if releases != 0 {
		t.Fatalf("first release fired %d times, want 0 (still held)", releases)
	}
	r2()
	if releases != 1 {
		t.Fatalf("second release fired %d times, want 1", releases)
	}
	if a.awakeCount != 0 {
		t.Fatalf("awakeCount = %d after full release, want 0", a.awakeCount)
	}
}

func TestHoldAwakeErrorNoOp(t *testing.T) {
	oldPrevent := preventSleep
	t.Cleanup(func() { preventSleep = oldPrevent })
	preventSleep = func(reason string) (func(), error) {
		return nil, errFakeSleep
	}
	a := &App{}
	release := a.holdAwake("sync") // must not panic
	release()                      // no-op release
	if a.awakeCount != 0 {
		t.Fatalf("awakeCount = %d after error hold, want 0", a.awakeCount)
	}
}

type fakeErr string

func (e fakeErr) Error() string { return string(e) }

const errFakeSleep = fakeErr("sleep unavailable")
