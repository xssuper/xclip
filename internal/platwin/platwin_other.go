//go:build !windows

package platwin

// currentPlatform is the no-op platform for non-Windows builds: every gap
// answers "nothing here", so callers degrade instead of failing.
func currentPlatform() Platform {
	f := NewFake()
	return f.Platform()
}
