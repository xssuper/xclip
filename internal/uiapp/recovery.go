package uiapp

import (
	"net"
	"time"
)

// RecoveryDetector watches the default route and the wall clock for network
// changes and sleep/resume gaps (TieZ's network_recovery.rs): a changed
// default address or a poll gap over RESUME_GAP marks a pending recovery;
// the recovery fires at most once per RECOVERY_COOLDOWN.
const (
	recoveryPollInterval = 5 * time.Second
	resumeGap            = 20 * time.Second
	recoveryCooldown     = 10 * time.Second
)

// netSnapshot is one observation of the route out.
type netSnapshot struct {
	defaultAddr string
}

// defaultRoute reports the local address of the default route (the source
// address the OS would use to reach the internet); "" when unknown.
func defaultRoute() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return ""
	}
	return addr.IP.String()
}

// RecoveryDetector is the stateful observer; Observe returns true when a
// recovery should run.
type RecoveryDetector struct {
	network      netSnapshot
	lastPoll     time.Time
	lastRecovery time.Time
	pending      bool
	now          func() time.Time
	wall         func() time.Time
	route        func() string
}

// NewRecoveryDetector builds the detector with the real clock and route.
func NewRecoveryDetector() *RecoveryDetector {
	return &RecoveryDetector{now: time.Now, wall: time.Now, route: defaultRoute}
}

// Observe folds one observation in and reports whether to recover. wake is
// an explicit request (the user reconnected, the app was woken).
func (d *RecoveryDetector) Observe(wake bool) bool {
	now := d.now()
	wall := d.wall()
	snapshot := netSnapshot{defaultAddr: d.route()}
	if snapshot.defaultAddr != "" {
		// Only the route out matters: extra interfaces coming and going
		// (IPv6 temporary addresses, VPN adapters) must not restart healthy
		// connections.
		if d.network.defaultAddr != "" && d.network.defaultAddr != snapshot.defaultAddr {
			d.pending = true
		}
		d.network = snapshot
	}
	if !d.lastPoll.IsZero() && wall.Sub(d.lastPoll) > resumeGap {
		// Also catches suspend/resume, where a monotonic clock may pause.
		d.pending = true
	}
	d.lastPoll = wall
	d.pending = d.pending || wake
	if d.pending && (d.lastRecovery.IsZero() || now.Sub(d.lastRecovery) >= recoveryCooldown) {
		d.pending = false
		d.lastRecovery = now
		return true
	}
	return false
}

// startRecoveryLoop polls the detector and runs the recovery (MQTT
// reconnect + a queued sync) when it fires. The loop runs on the app's
// PostAfter schedule in production; tests drive Observe directly. It starts
// once: wireNetwork runs on every settings save, and a second chain would
// pile up timers (the detector's cooldown hides the duplicates, but the
// chain itself would grow without bound).
func (a *App) startRecoveryLoop() {
	if a.recovery == nil {
		a.recovery = NewRecoveryDetector()
	}
	if a.recoveryStarted || a.app == nil {
		return
	}
	a.recoveryStarted = true
	var tick func()
	tick = func() {
		if a.recovery.Observe(false) {
			a.runRecovery()
		}
		if a.app != nil {
			a.app.PostAfter(recoveryPollInterval, tick)
		}
	}
	a.app.PostAfter(recoveryPollInterval, tick)
}

// runRecovery reconnects the MQTT client and queues a sync. The
// client keeps running: Restart drops the connection and wakes the
// Run loop, which dials again and re-subscribes through OnConnect
// (the review's critical #2 — Close+Dial left Run stopped forever).
func (a *App) runRecovery() {
	if a.MQTT != nil {
		a.MQTT.Restart()
	}
	if a.Sync != nil {
		a.Sync.RequestSync()
	}
}

// RequestRecovery asks for an immediate recovery check (the explicit wake
// path: settings changed, the user reconnected).
func (a *App) RequestRecovery() {
	if a.recovery != nil {
		a.recovery.Observe(true)
	}
	a.runRecovery()
}
