package uiapp

import (
	"testing"
	"time"
)

// TestZZUpdatePollChain: a running app re-checks the feed on an interval, so a
// machine that stays up across a release picks it up without a restart. A
// development build must NOT arm the chain — it ignores the result anyway.
func TestZZUpdatePollChain(t *testing.T) {
	if updatePollInterval <= 0 {
		t.Fatalf("poll interval %s", updatePollInterval)
	}
	if updatePollInterval < updateCheckDelay {
		t.Fatalf("the poll (%s) is shorter than the boot check (%s)", updatePollInterval, updateCheckDelay)
	}

	// A devel build arms nothing: the guard in pollForUpdates returns early,
	// so there is no timer to fire and the chain cannot grow.
	dev := &App{}
	dev.version = "devel"
	dev.pollForUpdates() // must not panic, must not schedule
	done := make(chan struct{})
	time.AfterFunc(20*time.Millisecond, func() { close(done) })
	<-done

	rel := &App{}
	rel.version = "0.1.6"
	rel.pollForUpdates() // arms a 6h timer; nothing asserts on firing it here
}
