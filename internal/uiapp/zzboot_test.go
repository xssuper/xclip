package uiapp

import (
	"testing"
)

// TestZZBootUpdateGuard: the start-up check is scheduled once, and a
// development build raises no update notice — the update client downgrades
// "devel" to v0.0.0, so every feed would look newer and nag on every start.
func TestZZBootUpdateGuard(t *testing.T) {
	dev := &App{}
	dev.version = "devel"
	notified := 0
	dev.notifyFn = func(title, body string) { notified++ }

	dev.checkForUpdateAtBoot()
	if !dev.updateBootDone {
		t.Fatal("the boot check was not marked done")
	}
	dev.checkForUpdateAtBoot() // idempotent: a second call must not re-schedule

	// The scheduled body, run directly: a devel build stays silent.
	dev.notifyIfUpdate()
	if notified != 0 {
		t.Fatalf("devel build notified %d time(s)", notified)
	}

	rel := &App{}
	rel.version = "0.1.4"
	rel.checkForUpdateAtBoot()
	if !rel.updateBootDone {
		t.Fatal("a release build did not mark the boot check done")
	}
}
