package uiapp

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"os"
	"time"

	"github.com/vivaui/viva/update"

	"xclip/internal/i18n"
)

// feedURL is the signed update feed (spec ruling #6): an HTTPS host serves an
// Ed25519-signed latest.json + .sig, produced by `viva feed`. It defaults to
// the project's GitHub Pages; change it (and re-run scripts/make-feed.sh) when
// the feed moves to another domain.
const feedURL = "https://xssuper.github.io/xclip/latest.json"

// feedPublicKey is the deployed feed's Ed25519 public key (base64 or hex), the
// public half of the update.key the feed is signed with (scripts/make-feed.sh
// prints it and warns when the two differ). update.New requires at least one
// key and always verifies the signature, so a feed signed with another key is
// ignored: Check logs and stays quiet rather than crashing.
const feedPublicKey = "s1nTRmfe3DS7QhVHGEfKmGtQuVe4xkN/Gehe9GQL8oY="

// appID is the feed's application identifier (viva.toml [app] id).
const appID = "name.xclip.xclip"

// updateChannel is the release channel the app follows.
const updateChannel = "stable"

// updateClient builds the viva update client for this install.
func (a *App) updateClient() *update.Client {
	return a.updateClientWith(feedURL)
}

// updateClientWith builds a client against an explicit feed URL (tests point
// it at an httptest server). A checkout build reports "devel", which is not a
// semver the update client accepts: fall back to the lowest version so the
// client builds and simply never reports an update for a development build.
func (a *App) updateClientWith(url string) *update.Client {
	current := a.Version()
	if current == "" || current == "devel" {
		current = "v0.0.0"
	}
	cfg := update.Config{
		FeedURL: url,
		App:     appID,
		Channel: updateChannel,
		Current: current,
	}
	// A test feed server speaks TLS with a self-signed certificate; trust it
	// so Check can reach it (production uses the default HTTPS client).
	if a.testFeedHTTP != nil {
		cfg.HTTP = a.testFeedHTTP
	}
	if a.testPublicKey != nil {
		cfg.PublicKeys = []ed25519.PublicKey{a.testPublicKey}
	} else if feedPublicKey != "" {
		if key, err := update.ParsePublicKey(feedPublicKey); err == nil {
			cfg.PublicKeys = []ed25519.PublicKey{key}
		} else {
			log.Printf("xclip: update key: %v", err)
		}
	}
	client, err := update.New(cfg)
	if err != nil {
		log.Printf("xclip: update client: %v", err)
		return nil
	}
	return client
}

// updateCheckDelay is how long after boot the automatic check waits: long
// enough that startup (store open, clipboard capture, window show) is not
// competing for the network, short enough that the user sees the notice in the
// session they just started.
const updateCheckDelay = 15 * time.Second

// checkForUpdateAtBoot schedules one automatic check shortly after start-up.
// It only NOTICES: a newer release raises the notification naming its version
// and leaves the install to the tray's 检查更新 (or the next manual click), so
// an update never restarts the app while the user is working. A check that
// finds nothing, or a feed that is unreachable, stays silent.
func (a *App) checkForUpdateAtBoot() {
	if a.updateBootDone {
		return
	}
	a.updateBootDone = true
	time.AfterFunc(updateCheckDelay, a.autoUpdate)
	a.pollForUpdates()
}

// updatePollInterval is how often a RUNNING app re-checks the feed. Six hours:
// the app lives in the tray for days, and a machine that stays up across a
// release should pick it up without a restart — while a shorter interval would
// only burn a request against a feed that changes a few times a year.
const updatePollInterval = 6 * time.Hour

// pollForUpdates re-checks the feed every updatePollInterval for as long as the
// app runs. It chains AfterFunc rather than using a ticker, so the interval
// restarts AFTER each check completes: a slow download must not overlap the
// next check, and an install that quits ends the chain with the process (the
// new instance schedules its own boot check).
func (a *App) pollForUpdates() {
	// No point re-checking a build that would ignore the result anyway.
	if v := a.Version(); v == "" || v == "devel" {
		return
	}
	time.AfterFunc(updatePollInterval, a.updatePollTick)
}

// updatePollTick is one polling cycle: check, then arm the next one.
func (a *App) updatePollTick() {
	a.autoUpdate()
	a.pollForUpdates()
}

// autoUpdate runs the whole hand-off unattended: fetch the feed, and when a
// newer release exists, download its Windows NSIS archive, install it and let
// the helper relaunch the app. The tray's 检查更新 stays the explicit path (it
// reports "已是最新" when there is nothing to do); this one is silent until
// there is something to install, because a background check that fails or finds
// nothing should not interrupt.
//
// It runs on the app's goroutine, not the window thread: Download blocks for the
// size of the installer and Install returns only after quit, exactly as the
// manual path does.
func (a *App) autoUpdate() {
	// A checkout build reports "devel", which the client downgrades to v0.0.0 —
	// every feed would then look newer and reinstall on every start. Only a
	// released build updates itself.
	if v := a.Version(); v == "" || v == "devel" {
		return
	}
	client := a.updateClient()
	if client == nil {
		return
	}
	feed, err := client.Check(context.Background())
	if err != nil || feed == nil {
		// Unreachable feed, bad signature or already current: say nothing.
		return
	}
	asset, err := feed.Asset("windows", "amd64")
	if err != nil {
		log.Printf("xclip: auto-update asset: %v", err)
		return
	}
	a.notify(i18n.T("app_name"), i18n.T("update_downloading")+": "+feed.Latest.Version)
	if err := a.installUpdate(asset, feed.Latest.Version, a.quit); err != nil {
		if errors.Is(err, update.ErrManagedExternally) || errors.Is(err, update.ErrNotWritable) {
			// A portable install: nothing to run an installer on. Tell the user
			// rather than silently doing nothing.
			a.notify(i18n.T("app_name"), i18n.T("update_error_message"))
			return
		}
		log.Printf("xclip: auto-update install: %v", err)
	}
}

// checkForUpdate is the tray's 检查更新: fetch the feed, and when a newer
// release exists, download its Windows NSIS archive and install it (quitting
// into the installer). A feed that is not newer, unreachable, or unsigned for
// this app is silent or a hint — never a crash.
func (a *App) checkForUpdate() {
	client := a.updateClient()
	if client == nil {
		return
	}
	feed, err := client.Check(context.Background())
	if err != nil {
		// Unreachable feed / bad signature / wrong app: log, stay quiet.
		log.Printf("xclip: check update: %v", err)
		return
	}
	if feed == nil {
		a.notify(i18n.T("app_name"), i18n.T("update_up_to_date"))
		return
	}
	asset, err := feed.Asset("windows", "amd64")
	if err != nil {
		log.Printf("xclip: update asset: %v", err)
		return
	}
	a.notify(i18n.T("app_name"), i18n.T("new_version_found")+": "+feed.Latest.Version)
	if err := a.installUpdate(asset, feed.Latest.Version, a.quit); err != nil {
		if errors.Is(err, update.ErrManagedExternally) || errors.Is(err, update.ErrNotWritable) {
			// A portable/managed install: point at the manual download.
			a.notify(i18n.T("app_name"), i18n.T("update_error_message"))
			return
		}
		log.Printf("xclip: install update: %v", err)
	}
}

// installUpdate downloads the asset and installs it, quitting through quit.
// It is a method so tests drive the ErrManagedExternally path without a real
// download.
func (a *App) installUpdate(asset update.Asset, version string, quit func()) error {
	dir, err := os.MkdirTemp("", "xclip-update")
	if err != nil {
		return err
	}
	// Every path below that does not reach Install leaves `dir` behind — the
	// portable install hits it on EVERY check — so clean it up unless the
	// installer takes the artifact over.
	installed := false
	defer func() {
		if !installed {
			_ = os.RemoveAll(dir)
		}
	}()
	client := a.updateClient()
	if client == nil {
		return errors.New("uiapp: no update client")
	}
	// A portable (ZIP) install is owned by the package manager or the user:
	// there is nothing to run an installer on, so report it as managed and let
	// the caller fall back to a manual-download hint.
	if asset.Format == update.FormatZIP {
		return update.ErrManagedExternally
	}
	artifact, err := client.Download(context.Background(), asset, dir, nil)
	if err != nil {
		return err
	}
	err = update.Install(update.InstallOptions{
		Artifact: artifact,
		Asset:    asset,
		Version:  version,
		App:      appID,
	}, quit)
	// Install moved the artifact out of dir; removing dir afterwards is safe.
	installed = true
	return err
}
