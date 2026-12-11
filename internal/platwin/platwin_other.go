//go:build !windows

package platwin

// currentPlatform is the no-op platform for non-Windows builds: every gap
// answers "nothing here", so callers degrade instead of failing.
func currentPlatform() Platform {
	f := NewFake()
	return f.Platform()
}

// ClipboardSequence is 0 on platforms without a counter.
func ClipboardSequence() int64 { return 0 }

// ClipboardOwnerHWND is 0 on platforms without clipboard owners.
func ClipboardOwnerHWND() uintptr { return 0 }

// SingleInstance is always true off Windows: there is no named mutex to share,
// so every process is "the first" and opens its window.
func SingleInstance() bool { return true }
