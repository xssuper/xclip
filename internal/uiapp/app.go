package uiapp

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"bytes"
	"crypto/ed25519"
	_ "embed"
	"image"
	"image/color"
	"net/http"
	"sync"
	"xclip/internal/clipops"
	"xclip/internal/clipwatch"
	"xclip/internal/i18n"
	"xclip/internal/imps"
	"xclip/internal/mqttsvc"
	"xclip/internal/platwin"
	"xclip/internal/store"
	"xclip/internal/syncsvc"
	"xclip/internal/thumbs"
	"xclip/internal/xfer"
)

// copyNoticeLife is how long the copy confirmation stays on screen. It is long
// enough to be read and short enough not to sit over the window afterwards: a
// new copy replaces the notice and restarts the window.
const copyNoticeLife = 1500 * time.Millisecond

// App wires the whole application: the store, the capture pipeline, the
// clipboard watcher, the main window, the tray status item, the global
// shortcuts and the notifications. Run boots it on the platform; the tests
// drive the same wiring through a headless host.
type App struct {
	Store    *store.Store
	Pipeline *clipops.Pipeline
	Watcher  *clipwatch.Watcher
	Plat     platwin.Platform

	// DataDir is where attachments and the session directory live.
	DataDir string

	main             *MainModel
	window           *app.Window
	status           *app.StatusItem
	invalid          *app.Invalidator
	app              *app.Application
	application      *app.Application
	settingsModel    *SettingsModel
	hotkeys          []func() // stop functions
	settings         *Settings
	testHost         app.Host
	testWindow       app.WindowControl
	testStatus       app.StatusItemControl
	testWindowHidden bool
	// quitAfterBoot ends the native message loop right after boot (tests:
	// the wiring is asserted from the App, the loop has nothing to serve).
	quitAfterBoot bool
	// OpenEntryWith overrides how entries open (tests inject a recorder).
	OpenEntryWith func(e store.Entry) error
	// watches follows entry files for external-editor sync-back.
	watches    map[int64]*app.DirectoryWatch
	watchedID  int64 // the entry whose file is currently watched
	watchPaths map[int64]string
	// Sync/MQTT: the P3 network stack (nil when unconfigured).
	Sync  *syncsvc.Engine
	MQTT  *mqttsvc.Client
	mqttH *mqttsvc.Handler
	// recovery watches the network for wake/change events.
	recovery *RecoveryDetector
	// lastNotified is the MQTT notification's same-text dedup (XClip's
	// LAST_NOTIFIED: a 10-second window, not "forever").
	lastNotified   string
	lastNotifiedAt time.Time
	// recoveryStarted guards the recovery loop's single start (wireNetwork
	// runs on every settings save).
	recoveryStarted bool
	// seqQueue/seqPaster drive sequential paste.
	seqQueue  *clipops.SeqQueue
	seqPaster *clipops.SeqPaster
	// paused is the tray's 暂停记录 state (XClip's USER_RECORDING_PAUSED).
	paused bool
	// version is the release version (Options.Version); empty = a development
	// build, which Version() reports as "devel".
	version string
	// awakeMu/awakeCount/awakeHold drive holdAwake's reference-counted sleep
	// prevention (P5: a sync cycle or an export/import keeps the machine up).
	awakeMu    sync.Mutex
	awakeCount int
	awakeHold  func()
	// awakeSync is the sync cycle's sleep-prevention release (held while a
	// cycle runs, released when it ends); nil when no cycle is running.
	// awakeSyncMu guards it: the engine reports status on its own goroutine.
	awakeSync   func()
	awakeSyncMu sync.Mutex
	// networkSig is the signature of the settings and secrets the running
	// network stack was built from; a settings save that leaves it unchanged
	// does not rebuild the stack.
	networkSig string
	// docked is the screen edge the main window is tucked into (P5 edge
	// docking); dockWindow lets a test drive onFrameChanged without a real
	// window (nil in production until the main window opens).
	docked     dockEdge
	dockWindow dockWindow
	// stickers are the open desktop sticker windows (P5); each holds its
	// model so a close can drop it.
	stickers []*StickerModel
	// importReport is the last Ditto import's outcome (P5), shown by the
	// settings data group's import result line.
	importReport *imps.Report
	// transferReport/transferWarn are the last XCLIPFR export/import's
	// outcome and error (P5), shown by the settings data group.
	transferReport *xfer.Report
	transferWarn   string
	// notifyFn overrides the notification sink (P5 tests record updates'
	// notifications); nil uses app.SendNotification.
	notifyFn func(title, body string)
	// transientNotify is how long a transient notification stays on screen
	// (copyNoticeLife for the copy confirmation). A Windows balloon has no
	// lifetime of its own — viva says no application-specific timeout lives
	// there — so the app withdraws it; zero leaves every notification to the
	// platform.
	transientNotify time.Duration
	// notice is the transient notification on screen, noticeStop its timer.
	notice     *app.NotificationHandle
	noticeStop func()
	// updateBootDone says the start-up update check has been scheduled (once).
	updateBootDone bool
	// testFeedHTTP is the HTTP client the update tests inject (a TLS-trusting
	// client for the httptest feed server); nil uses the default.
	testFeedHTTP *http.Client
	// settingsWindow is the settings window while it is open (nil otherwise).
	settingsWindow *app.Window
	// The other secondary windows dedup the same way: a repeated tray click
	// used to stack another window on top of the existing one.
	emojiWindow *app.Window
	tagWindow   *app.Window
	aboutWindow *app.Window
	// settingsInvalid repaints that window (invalidate calls it so a sync
	// status change refreshes the settings page's counters).
	settingsInvalid *app.Invalidator
	// testPublicKey overrides the feed's verification key in the update tests.
	testPublicKey ed25519.PublicKey
	// theme is the page theme every window paints with (P4): light, dark or
	// (in auto mode) whichever follows the system. refreshTheme recomputes it.
	theme *gfx.Theme
}

// Version reports the running version: the injected release version, or
// "devel" for a build from a checkout (no -ldflags injection).
func (a *App) Version() string {
	if a.version == "" {
		return "devel"
	}
	return a.version
}

// togglePause flips recording pause (the tray's check item).
func (a *App) togglePause() {
	a.paused = !a.paused
	if a.Watcher != nil {
		a.Watcher.SetPaused(a.paused)
	}
}

// clearFromTray empties the history from the tray (pinned/tagged survive).
func (a *App) clearFromTray() {
	if a.main == nil {
		return
	}
	removed := a.main.ClearHistory()
	if removed > 0 {
		a.notify(i18n.T("clear_history"), itoaUI(removed))
		a.invalidate()
	}
}

func itoaUI(n int) string { return strconv.Itoa(n) }

// Options configures Run.
type Options struct {
	DataDir string
	// Platform overrides platwin.Current() (tests inject a fake).
	Platform *platwin.Platform
	// NoTray skips the status item (headless tests without a tray host).
	NoTray bool
	// NoStartupCapture skips capturing the clipboard at boot (tests: the
	// process clipboard carries the previous test's content).
	NoStartupCapture bool
	// Version is the release version (cmd/xclip's -ldflags -X main.version);
	// empty means a development build, which App.Version reports as "devel".
	Version string
	// FirstInstance overrides platwin.SingleInstance (tests run many processes'
	// worth of Runs in one test binary, where the named mutex would always say
	// "second instance" after the first). Nil means ask the platform.
	FirstInstance *bool
}

// Run boots the application and blocks until its last window closes.
func Run(opts Options) error {
	dataDir := opts.DataDir
	if dataDir == "" {
		home, err := userDataDir()
		if err != nil {
			return err
		}
		dataDir = home
	}
	s, err := store.Open(filepath.Join(dataDir, "xclip.db"))
	if err != nil {
		return fmt.Errorf("xclip: open store: %w", err)
	}
	// Single instance: a second launch wakes the first window and exits rather
	// than fighting it for the clipboard and the global hotkeys.
	first := opts.FirstInstance
	if first == nil {
		v := platwin.SingleInstance()
		first = &v
		log.Printf("xclip: single-instance check: first=%v", v)
	}
	if !*first {
		log.Printf("xclip: another instance is running; waking it and exiting")
		return nil
	}
	log.Printf("xclip: first instance; data dir %s", dataDir)

	plat := platwin.Current()
	if opts.Platform != nil {
		plat = *opts.Platform
	}
	a := &App{
		Store:    s,
		Pipeline: &clipops.Pipeline{Store: s, DataDir: dataDir, Dedup: true, Persistent: true},
		Plat:     plat,
		DataDir:  dataDir,
	}
	return app.RunApplication(func(application *app.Application) error {
		return a.start(application, opts)
	})
}

// start is the RunApplication body: it boots against the concrete
// *app.Application (production) or, under a test runner, against the host
// RunApplication handed it.
func (a *App) start(application *app.Application, opts Options) error {
	a.app = application
	a.application = application
	return a.boot(opts)
}

// startWithHost boots against a test app.Host (no native windows).
func (a *App) startWithHost(application *app.Application, host app.Host, opts Options) error {
	a.app = application
	a.application = application
	a.testHost = host
	return a.boot(opts)
}

// boot is the shared body: settings, watcher, window, tray, hotkeys.
func (a *App) boot(opts Options) error {
	a.version = opts.Version
	// Settings first: the language and the hotkeys come from the store.
	a.settings = LoadSettings(a.Store)
	i18n.Set(i18n.Locale(a.settings.Language))
	// The page theme (P4): every window paints with a.theme.
	a.theme = a.themePage(a.settings.Theme)
	// In auto mode, follow the system's light/dark switches.
	app.WatchSystemAppearance(func() {
		if a.settings != nil && normalizeTheme(a.settings.Theme) == "auto" {
			a.refreshTheme()
		}
	})
	// Calibrate the autostart setting from the OS BEFORE the settings model is
	// built: the registry/startup list is the truth and the settings row can
	// drift, and seeding the model first froze the pre-calibration value in its
	// change snapshots — so opening the settings page reported one phantom
	// autostart edit whenever the two disagreed.
	if enabled, err := app.AutostartEnabled("name.xclip"); err == nil && enabled != a.settings.Autostart {
		a.settings.Autostart = enabled
		a.settings.Save(a.Store)
	}
	// The copy confirmation is transient: a Windows balloon outlives its welcome
	// (viva has no timeout of its own), and it is the one notification a user
	// sees after every single copy.
	a.transientNotify = copyNoticeLife
	a.settingsModel = NewSettingsModel(a.Store, a.settings)
	a.settingsModel.OnSave = a.onSettingsSaved
	a.settingsModel.SyncStatus = a.syncStatusView
	a.settingsModel.OnAutostart = func(enabled bool) error {
		return app.SetAutostart(app.Autostart{ID: "name.xclip", Name: "XClip"}, enabled)
	}
	a.applyPipelineSettings()

	a.main = &MainModel{Store: a.Store}
	// The detail pane's split view comes from the settings (the review's
	// critical #1: the pane existed but nothing turned it on).
	a.main.SplitView = a.settings.SplitView
	a.main.Notify = func(title, body string) { a.notify(title, body) }
	a.main.Paste = func(e store.Entry) error {
		// Write-back only: CopyEntry owns the use count (one per copy).
		if err := clipops.WriteClipboardForTest(e, false); err != nil {
			return err
		}
		// Click-copy-only: the content stays on the clipboard for the
		// user's own keys (XClip's paste:false).
		if a.settings != nil && a.settings.ClickCopyOnly {
			return nil
		}
		if a.settings != nil && a.settings.AutoPaste && a.Plat.Paste != nil {
			if err := a.Plat.Paste.Paste(true); err != nil {
				return err
			}
			a.playPasteSound()
		}
		return nil
	}
	a.main.OpenSettings = a.openSettings
	a.main.OpenNote = func(e store.Entry) { a.openNoteFor(e) }
	a.main.TagMenu = a.tagSubmenu
	a.main.HideAfterCopy = a.hideMain
	a.main.Settings = a.settings
	a.main.OpenEntry = func(e store.Entry) { _ = a.OpenEntry(e) }
	a.main.RevealEntry = func(e store.Entry) { _ = a.RevealEntry(e) }
	a.wireDetail()
	a.main.CopyToClipboard = func(text string) error {
		return a.ownWrite(func() error { return app.SetClipboardText(text) })
	}
	a.main.OnSelectionChanged = func(e store.Entry) {
		// Release the entry watched LAST first: switching from one file entry
		// to another used to keep the previous watch registered, and a.watches
		// grew with every file entry ever selected.
		if a.watchedID != 0 && a.watchedID != e.ID {
			a.UnwatchEntryFile(a.watchedID)
		}
		// File/video entries: follow the source file so an external
		// editor's save refreshes the pane (and drops its stale
		// thumbnail). Anything else: stop watching.
		if e.ContentType == "file" || e.ContentType == "video" || e.ContentType == "image" {
			path := strings.SplitN(e.Content, "\n", 2)[0]
			if path != "" {
				id := e.ID
				a.WatchEntryFile(id, path, func() {
					thumbs.RemoveCached(path)
					// The watch wakes on its own goroutine: hand the model
					// mutations to the window thread, or a repaint reads the
					// list while it is being re-queried.
					update := func() {
						// RowLead memoises its bitmap per entry id: without
						// dropping it here the list row keeps showing the
						// PRE-edit picture even though the thumbnail cache
						// was cleared.
						a.main.InvalidateLead(id)
						a.main.Refresh()
						a.invalidate()
					}
					if a.invalid == nil {
						update()
						return
					}
					a.invalid.Post(update)
				})
				return
			}
		}
		a.UnwatchEntryFile(e.ID)
		a.watchedID = 0
	}
	a.main.Unwatch = a.UnwatchEntryFile
	a.main.SessionEntries = func() []*store.Entry {
		if a.Pipeline == nil {
			return nil
		}
		return a.Pipeline.SessionEntries()
	}
	a.main.SessionUpdate = func(id int64, fn func(e store.Entry) store.Entry) bool {
		if a.Pipeline == nil {
			return false
		}
		return a.Pipeline.SessionUpdate(id, fn)
	}
	a.main.SessionDelete = func(id int64) bool {
		if a.Pipeline == nil {
			return false
		}
		if !a.Pipeline.SessionDelete(id) {
			return false
		}
		// The deleted entry's attachment is unreachable now; without the sweep
		// it sits in the session directory until the next start.
		_, _ = a.Pipeline.SweepSession(nil)
		return true
	}
	// XClip's startup sweep: the previous run's session images are unreachable.
	_ = store.ClearSessionRoot(a.DataDir)
	// The clipboard writers: Viva's APIs, marked as XClip's own write so the
	// watcher does not capture the paste echo.
	clipops.WireClipboard(
		func(text string) error { return a.ownWrite(func() error { return app.SetClipboardText(text) }) },
		func(html, alt string) error {
			return a.ownWrite(func() error { return app.SetClipboardHTML(html, alt) })
		},
		func(png []byte) error { return a.ownWrite(func() error { return app.SetClipboardImage(png) }) },
		func(files []string) error {
			return a.ownWrite(func() error { return app.SetClipboardFiles(files) })
		},
	)
	a.Watcher = clipwatch.New(a.Pipeline, a.Plat, a.onCaptured)
	a.Watcher.SetClipboard(a.readClipboard)
	a.Watcher.SetSequence(a.clipboardSequence)
	// The network stack: WebDAV sync + MQTT notice/ingest + recovery.
	a.wireNetwork()

	// One automatic update notice shortly after boot (the tray's 检查更新 stays
	// the manual, installing path). Scheduled here so a headless/test run that
	// never reaches the window still gets exactly one.
	a.checkForUpdateAtBoot()

	// The main window: close hides it (the tray keeps the app alive).
	a.invalid = &app.Invalidator{}
	a.main.OnChange = a.invalidate
	page := ui.NewPage(ui.PageConfig{View: a.main.Page, Theme: a.theme})
	config := app.Config{
		// The window title carries the running version: with a released build it
		// reads "XClip 0.1.6", and a development build "XClip devel" — the same
		// string the about box shows, so the two never disagree.
		Title: "XClip " + a.Version(),
		Icon:  windowIcon(),
		// Sized to the type-filter chip row: eight tabs span 518–556px depending
		// on the locale, so 640 leaves the row its natural width plus the page
		// padding, instead of the old 760 which left the chips swimming in space.
		Width:  640,
		Height: 520,
		// The chips must fit at the minimum too (556px in English): below that
		// the tab row wraps and the toolbar jumps.
		MinWidth:    600,
		MinHeight:   320,
		Invalidator: a.invalid,
		OnCloseRequest: func(allow func()) {
			// XClip semantics: closing hides to the tray; Quit is the tray's.
			a.toggleMain()
		},
		OnClosed:      func() { a.window = nil },
		OnFrameChange: func(frame gfx.Rect) { a.onFrameChanged(frame) },
	}
	declared := ui.Configure(page, config)
	if a.testHost != nil {
		// RunApplication counts windows the *Application opened; open one
		// through it (the test host records and drives it) so the count holds.
		w, err := a.application.OpenWindow(declared, nil)
		if err != nil {
			return fmt.Errorf("xclip: open main window: %w", err)
		}
		a.window = w
		a.testWindow = w
	} else {
		window, err := a.application.OpenWindow(declared, nil)
		if err != nil {
			return fmt.Errorf("xclip: open main window: %w", err)
		}
		a.window = window
	}
	// The split view is the user's to enable by dragging the window wider; the
	// frame handler keeps WindowWide in step from here on.
	if a.main != nil {
		a.main.WindowWide = true
	}
	a.main.Refresh()

	// Tray.
	if !opts.NoTray {
		if a.testHost != nil {
			item, err := a.testHost.AddStatusItem(a.trayConfig())
			if err != nil {
				return fmt.Errorf("xclip: tray: %w", err)
			}
			a.testStatus = item
		} else {
			item, err := a.application.AddStatusItem(a.trayConfig())
			if err != nil {
				return fmt.Errorf("xclip: tray: %w", err)
			}
			a.status = item
		}
	}

	// Global shortcuts.
	a.registerHotkeys()

	// Clipboard watching starts last: everything it captures has a UI to land in.
	if opts.NoStartupCapture {
		a.Watcher.SkipInitial()
	}
	if err := a.Watcher.Start(); err != nil {
		return fmt.Errorf("xclip: clipboard watch: %w", err)
	}
	// The platform listener: every clipboard change triggers a capture.
	// Trigger is non-blocking (a pending flag + a capacity-1 channel), so
	// calling it from the event-loop thread is safe.
	if err := app.OnClipboardChange(a.Watcher.Trigger); err != nil {
		return fmt.Errorf("xclip: clipboard listener: %w", err)
	}
	if a.quitAfterBoot {
		// Release what the process holds, but NOT the engines or the store: the
		// headless tests inspect a.Sync/a.Store after boot. Skipping this entirely
		// left every test holding a live watcher goroutine, its global hotkey
		// registrations and a native window, so the next test hit "hot key
		// already registered" and "clipboard: access is denied".
		a.releaseProcess()
	}
	return nil
}

// releaseProcess stops everything the process owns EXCEPT the data: the
// clipboard watcher, the global hotkeys and the network engines' goroutines.
// quit() adds the store close and the engine teardown on top; the headless test
// path uses this so its post-boot assertions still see the engines.
func (a *App) releaseProcess() {
	for _, stop := range a.hotkeys {
		stop()
	}
	a.hotkeys = nil
	// A queued timer must not touch an application that has gone.
	a.dismissNotice()
	// Close the windows this app opened: app.Quit ends the message loop but a
	// window the host still holds keeps the CLIPBOARD open, and the next test's
	// paste then failed with "access is denied" (running the same test twice in
	// one process was enough to show it).
	if a.window != nil {
		a.window.Close()
		a.window = nil
	}
	for _, w := range []*app.Window{a.settingsWindow, a.emojiWindow, a.tagWindow, a.aboutWindow} {
		if w != nil {
			w.Close()
		}
	}
	a.settingsWindow, a.emojiWindow, a.tagWindow, a.aboutWindow = nil, nil, nil, nil
	if a.app != nil {
		a.app.Quit()
	}
	// The watcher stays: the headless tests drive it after boot (Trigger and
	// SetClipboard), and stopping it broke every e2e flow. Its clipboard handle
	// is opened and closed per read, so it does not hold the clipboard between
	// events.
}

func (a *App) mainWindow() *app.Window {
	if a.window != nil {
		return a.window
	}
	return nil
}

func (a *App) invalidate() {
	if a.invalid != nil {
		a.invalid.Invalidate()
	}
	// The settings window shows the sync counters and status line: a status
	// change must repaint it too, or its ↑↓ numbers and state freeze at
	// whatever they were when the window opened (OnStatus only refreshed the
	// tray tooltip before).
	if a.settingsInvalid != nil {
		a.settingsInvalid.Invalidate()
	}
}

func (a *App) notify(title, body string) {
	// A new notification replaces the one on screen: two balloons at once read
	// as two events, and the copy confirmation is the one the user sees after
	// every single copy.
	a.dismissNotice()
	if a.notifyFn != nil {
		a.notifyFn(title, body)
		return
	}
	if a.transientNotify > 0 {
		a.notifyTransient(title, body)
		return
	}
	_ = app.SendNotification(app.Notification{Title: title, Body: body})
}

// notifyTransient shows a notification the app withdraws itself. A host that
// cannot withdraw one keeps the plain call, so a headless test still sees the
// notification and simply has nothing to close.
func (a *App) notifyTransient(title, body string) {
	if a.app == nil {
		_ = app.SendNotification(app.Notification{Title: title, Body: body})
		return
	}
	handle, err := a.app.ShowNotification(app.Notification{Title: title, Body: body}, app.NotificationEvents{})
	if err != nil || handle == nil {
		_ = app.SendNotification(app.Notification{Title: title, Body: body})
		return
	}
	a.notice = handle
	// The timer runs on the application loop, and a copy that arrives while the
	// previous notice is still up restarts it instead of racing to close a
	// handle that is already gone.
	if a.noticeStop != nil {
		a.noticeStop()
	}
	a.noticeStop = a.app.PostAfter(a.transientNotify, func() { a.dismissNotice() })
}

// dismissNotice withdraws the transient notification on screen, if one is. It
// is idempotent and safe from any goroutine: the timer, a new copy and the
// process teardown all reach it.
func (a *App) dismissNotice() {
	if a.noticeStop != nil {
		a.noticeStop()
		a.noticeStop = nil
	}
	if a.notice != nil {
		a.notice.Close()
		a.notice = nil
	}
}

// onCaptured runs on the watcher's worker goroutine: hand the entry to the
// window thread, then repaint.
func (a *App) onCaptured(entry store.Entry, merged bool) {
	// The copy feedback (XClip's play_ui_sound on a captured copy) runs on the
	// window thread with the update: onCaptured is the watcher's worker
	// goroutine, and keeping every UI touch there removes the one cross-thread
	// path that could re-enter a paint mid-declaration.
	update := func() {
		a.playCopySound()
		a.main.Refresh()
		a.invalidate()
	}
	if a.invalid == nil {
		update()
		return
	}
	if !a.invalid.Post(update) {
		// The invalidator is not open (a host that never wakes, as the test
		// host): apply the update inline so the model stays current.
		update()
	}
}

// readClipboard snapshots the clipboard for the watcher, XClip's priority:
// files > image > rich text > text.
func (a *App) readClipboard() clipwatch.ClipState {
	// The capture switches gate the two optional reads (the review's
	// important #8: capture_files / capture_rich_text were decorative).
	if a.capturesFiles() {
		if files, err := app.ClipboardFiles(); err == nil && len(files) > 0 {
			return clipwatch.ClipState{Kind: clipwatch.ClipFiles, Files: files}
		}
	}
	if app.HasClipboardImage() {
		if png, err := app.ClipboardImagePNG(); err == nil && len(png) > 0 {
			return clipwatch.ClipState{Kind: clipwatch.ClipImage, ImageBytes: png, ImagesExt: "png"}
		}
	}
	if a.capturesRichText() {
		if html, ok := a.Plat.HTML.ReadHTML(); ok && strings.TrimSpace(html) != "" {
			if text, err := app.ClipboardText(); err == nil {
				return clipwatch.ClipState{Kind: clipwatch.ClipRichText, Text: text, HTML: html}
			}
		}
	}
	if text, err := app.ClipboardText(); err == nil && strings.TrimSpace(text) != "" {
		return clipwatch.ClipState{Kind: clipwatch.ClipText, Text: text}
	}
	return clipwatch.ClipState{}
}

// capturesFiles/capturesRichText read the capture switches; a nil
// settings (tests) keeps both on, as the defaults do.
func (a *App) capturesFiles() bool {
	return a.settings == nil || a.settings.CaptureFiles
}

func (a *App) capturesRichText() bool {
	return a.settings == nil || a.settings.CaptureRichText
}

// clipboardSequence is the platform's change counter (GetClipboardSequenceNumber
// on Windows); 0 when the platform has none, which disables sequence dedup.
func (a *App) clipboardSequence() int64 { return platwin.ClipboardSequence() }

// themePage returns the page theme for a mode: "light" and "dark" are the
// two fixed looks, "auto" (and anything unknown) follows the system's
// appearance. The result is never nil.
func (a *App) themePage(mode string) *gfx.Theme {
	if mode == "light" {
		t := gfx.LightTheme()
		return &t
	}
	if mode == "dark" {
		t := gfx.DarkTheme()
		return &t
	}
	// auto (or a bad value): follow the system.
	if app.SystemAppearance() == app.AppearanceDark {
		t := gfx.DarkTheme()
		return &t
	}
	t := gfx.LightTheme()
	return &t
}

// refreshTheme recomputes a.theme from the current setting and asks every
// open window to repaint with it. The system watcher calls it when the mode is
// auto; the settings save path calls it on every theme change.
func (a *App) refreshTheme() {
	mode := "auto"
	if a.settings != nil {
		mode = normalizeTheme(a.settings.Theme)
	}
	next := a.themePage(mode)
	if a.theme == nil {
		a.theme = next
	} else {
		// Mutate in place: the open windows hold &a.theme, so replacing the
		// pointer would strand them on the old theme.
		*a.theme = *next
	}
	a.invalidate()
}

// trayConfig builds the status item: the tray.rs Labels, the open/pause/
// settings/check-update/help/quit menu.
func (a *App) trayConfig() app.StatusItemConfig {
	return app.StatusItemConfig{
		Tooltip: a.trayTooltip(),
		Icon:    trayIcon(),
		OnClick: func(app.StatusClick) { a.toggleMain() },
		Menu: func() []app.MenuItem {
			return []app.MenuItem{
				{Title: i18n.T("tray_open"), ID: "open", OnSelect: func() { a.toggleMain() }},
				{Title: i18n.T("emoji_panel"), ID: "emoji", OnSelect: func() { a.openEmojiPanel() }},
				{Title: i18n.T("tag_manager"), ID: "tags", OnSelect: func() { a.openTagManager() }},
				{Title: i18n.T("tray_settings"), ID: "settings", OnSelect: func() { a.openSettings() }},
				{Title: i18n.T("sync_now"), ID: "sync_now", Disabled: a.Sync == nil, OnSelect: func() { a.syncNow() }},
				{Title: i18n.T("tray_pause"), ID: "pause", Checked: a.paused, OnSelect: func() { a.togglePause() }},
				{Title: i18n.T("clear_history"), ID: "clear", OnSelect: func() { a.clearFromTray() }},
				{Separator: true},
				{Title: i18n.T("tray_check_update"), ID: "update", OnSelect: func() { a.checkForUpdate() }},
				{Title: i18n.T("tray_help"), ID: "help", OnSelect: func() { _ = app.OpenURL("https://github.com/xssuper/xclip") }},
				{Title: i18n.T("settings_about"), ID: "about", OnSelect: func() { a.openAbout() }},
				{Separator: true},
				{Title: i18n.T("tray_quit"), ID: "quit", OnSelect: func() { a.quit() }},
			}
		},
	}
}

// toggleMain shows or hides the main window (the tray's primary action).
func (a *App) toggleMain() {
	if a.testWindow != nil {
		if a.testWindowHidden {
			a.testWindow.Show()
			a.testWindowHidden = false
		} else {
			a.testWindow.Hide()
			a.testWindowHidden = true
		}
		return
	}
	w := a.mainWindow()
	if w == nil {
		return
	}
	if w.Hidden() {
		w.Show()
	} else {
		w.Hide()
	}
}

// wireDetail connects the detail pane's actions to the app.
func (a *App) wireDetail() {
	d := &a.main.Detail
	d.Store = a.Store
	d.Copy = func(e store.Entry) {
		_ = a.main.CopyEntry(e)
		if a.main.Notify != nil {
			a.main.Notify(i18n.T("app_name"), i18n.T("copied_to_clipboard"))
		}
		a.main.Refresh()
		a.invalidate()
	}
	d.TogglePin = func(e store.Entry) {
		a.main.TogglePin(e)
		a.invalidate()
	}
	d.Delete = func(e store.Entry) {
		a.main.DeleteEntry(e)
		a.invalidate()
	}
	d.Open = func(e store.Entry) { _ = a.OpenEntry(e) }
	d.Reveal = func(e store.Entry) { _ = a.RevealEntry(e) }
	d.Sticker = func(e store.Entry) { a.openSticker(e) }
	d.SaveNote = func(e store.Entry, note string) {
		a.main.SetNote(e, note)
		// XClip wakes the sync on a note save (update_entry_note →
		// request_cloud_sync); an edit is worth pushing at once.
		a.syncNow()
		a.main.Refresh()
		a.invalidate()
	}
	d.SetTags = func(e store.Entry, tags []string) {
		a.main.SetTags(e, tags)
		a.syncNow()
		a.main.Refresh()
		a.invalidate()
	}
}

// tagSubmenu declares one entry's tag submenu: every saved tag as a checked
// toggle, then "manage tags".
func (a *App) tagSubmenu(menu *ui.MenuItems, e store.Entry) {
	info, err := a.Store.TagInfo()
	if err == nil {
		has := map[string]bool{}
		for _, t := range e.Tags {
			has[t] = true
		}
		for _, ti := range info {
			tag := ti.Name
			on := has[tag]
			item := menu.Item(tag).Checked(on)
			if item.Clicked() {
				tags := append([]string{}, e.Tags...)
				if on {
					var kept []string
					for _, t := range tags {
						if t != tag {
							kept = append(kept, t)
						}
					}
					tags = kept
				} else {
					tags = append(tags, tag)
				}
				a.main.SetTags(e, tags)
				a.syncNow()
				a.main.Refresh()
				a.invalidate()
			}
		}
	}
	menu.Separator()
	if menu.Item(i18n.T("tag_manager")).Clicked() {
		a.openTagManager()
	}
}

// openEmojiPanel opens the emoji window.
func (a *App) openEmojiPanel() {
	model := NewEmojiPanelModel(a.Store, a.DataDir)
	model.Paste = func(content string) error {
		// Marked as the app's own write: the watcher must not capture
		// the panel's echo into the history (the review's important #7).
		return a.ownWrite(func() error { return app.SetClipboardText(content) })
	}
	// Favourite images paste as IMAGES (XClip's paste_content_transiently),
	// not as path text.
	model.PasteImage = func(path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return a.ownWrite(func() error { return app.SetClipboardImage(data) })
	}
	model.RemoveFavourite = func(path string) { model.RemoveFavorite(path) }
	// Favourite the image currently on the clipboard: the only way IN to the
	// favourites page (AddFavorite had no production caller).
	model.AddFromClipboard = func() error {
		data, err := app.ClipboardImagePNG()
		if err != nil || len(data) == 0 {
			return fmt.Errorf("uiapp: no image on the clipboard")
		}
		_, err = model.AddFavorite(data, "png")
		return err
	}
	model.OnChange = func() {
		// The panel persists the favourites through its own settings read; the
		// app's copy still held the old list, and the next settings save wrote
		// it back — a removed favourite came back as a dead path.
		a.settings = LoadSettings(a.Store)
		if a.settingsModel != nil {
			a.settingsModel.Store = a.settings
			a.settingsModel.Rebase()
		}
		if a.main != nil {
			a.main.Settings = a.settings
		}
		a.invalidate()
	}
	if a.emojiWindow != nil {
		a.emojiWindow.Show()
		return
	}
	win, err := ui.OpenWindow(a.app, app.Config{Title: i18n.T("emoji_panel"), Icon: windowIcon(),
		OnCloseRequest: func(allow func()) { a.emojiWindow = nil; a.subWindowClose(allow) },
		Width:          560, Height: 480},
		ui.PageConfig{View: model.Page, Theme: a.theme})
	if err != nil {
		log.Printf("xclip: emoji panel: %v", err)
		return
	}
	a.emojiWindow = win
}

// openTagManager opens the tag manager window.
func (a *App) openTagManager() {
	model := NewTagManagerModel(a.Store)
	model.OnChange = func() {
		// A rename or a delete rewrites every entry's tags: the sync delta
		// finds tag edits by tags_updated_at, so wake the sync the way the
		// tag submenu does — otherwise the remote keeps the old tag and a
		// later pull restores it.
		a.syncNow()
		a.main.Refresh()
		a.invalidate()
	}
	model.Notify = func(title, body string) { a.notify(title, body) }
	if a.tagWindow != nil {
		a.tagWindow.Show()
		return
	}
	win, err := ui.OpenWindow(a.app, app.Config{Title: i18n.T("tag_manager"), Icon: windowIcon(),
		OnCloseRequest: func(allow func()) { a.tagWindow = nil; a.subWindowClose(allow) },
		Width:          560, Height: 480},
		ui.PageConfig{View: model.Page, Theme: a.theme})
	if err != nil {
		log.Printf("xclip: tag manager: %v", err)
		return
	}
	a.tagWindow = win
}

// hideMain hides the main window (both window paths).
func (a *App) hideMain() {
	if a.testWindow != nil {
		a.testWindow.Hide()
		a.testWindowHidden = true
		return
	}
	if a.window != nil {
		a.window.Hide()
	}
}

// subWindowClose keeps a sub-window's close from ending the application: the
// main window (hidden to the tray, or open) is revealed first, so the window
// count never drops to zero behind the sub-window's back. Without it, closing
// the only visible sub-window quits the app even though the tray keeps it alive.
func (a *App) subWindowClose(allow func()) {
	if a.window != nil {
		a.window.Show()
	}
	allow()
}

// settingsKey feeds a key event to the hotkey field being recorded, from
// either key path the settings window has (OnKey for the named keys, OnShortcut
// for printable ones with modifiers). It is the same handler for both: on
// Windows a letter or a digit never arrives through OnKey, so recording from
// OnKey alone could not capture any ordinary combination.
func (a *App) settingsKey(e gfx.KeyEvent) gfx.EventResult {
	if a.settingsModel == nil || a.settingsModel.recordingHotkey == "" {
		return gfx.EventResult{}
	}
	if a.settingsModel.recordHotkey(e) {
		a.invalidate()
		return gfx.EventResult{Handled: true}
	}
	return gfx.EventResult{}
}

func (a *App) openSettings() {
	if a.settingsModel == nil {
		return
	}
	// Re-open: focus the window that is already there instead of stacking a
	// second one on top (each click used to OpenWindow again, leaking the old
	// window and showing two settings panels).
	if a.settingsWindow != nil {
		a.settingsWindow.Show()
		return
	}
	a.settingsModel.DataDir = a.DataDir
	a.settingsModel.OpenDataFolder = func() { _ = app.OpenPath(a.DataDir) }
	a.settingsModel.OpenImport = a.openImport
	a.settingsModel.ImportReport = func() *imps.Report { return a.importReport }
	a.settingsModel.ExportData = a.exportData
	a.settingsModel.PickImportFile = a.pickImportFile
	a.settingsModel.TransferReport = func() *xfer.Report { return a.transferReport }
	// Clearing the history lives in the settings data group now (the main
	// window's toolbar dropped the button as too destructive to sit beside the
	// search box). Clear the main list and refresh it.
	a.settingsModel.ClearHistory = func() int {
		removed := a.main.ClearHistory()
		a.main.Refresh()
		return removed
	}
	a.settingsModel.TransferWarn = func() string { return a.transferWarn }
	a.settingsModel.OpenAbout = a.openAbout
	settingsInv := &app.Invalidator{}
	// A hotkey is recorded from BOTH key paths: OnKey carries the named keys
	// (Escape cancels, Backspace clears, F1–F12), OnShortcut the printable ones
	// with modifiers. OnKey never sees a letter or a digit on Windows, so
	// without OnShortcut no ordinary combination could be recorded at all.
	sw, err := ui.OpenWindow(a.app, app.Config{
		Title: i18n.T("settings"), Icon: windowIcon(), Width: 640, Height: 720,
		MinWidth: 480, MinHeight: 360,
		Invalidator: settingsInv,
		OnKey:       a.settingsKey,
		OnShortcut:  a.settingsKey,
		OnCloseRequest: func(allow func()) {
			// A field the user was still typing in is committed here: the drafts
			// live on the model, and closing the window is the last chance to
			// write them.
			if a.settingsModel != nil {
				a.settingsModel.apply()
			}
			a.subWindowClose(allow)
		},
		OnClosed: func() {
			a.settingsWindow = nil
			a.settingsInvalid = nil
			if a.settingsModel != nil {
				a.settingsModel.endSession()
			}
		},
	}, ui.PageConfig{View: a.settingsModel.Page, Theme: a.theme})
	if err != nil {
		log.Printf("xclip: settings window: %v", err)
		return
	}
	a.settingsWindow = sw
	a.settingsInvalid = settingsInv
}

// openNoteFor opens the note editor for an entry (P2 grows it into the detail
// pane; P1 writes through a minimal dialog window).
func (a *App) openNoteFor(e store.Entry) {
	model := &NoteModel{Store: a.Store, Entry: e, Text: e.Note}
	model.OnSave = func(note string) {
		if a.main != nil {
			a.main.SetNote(e, note)
			a.main.Refresh()
		}
		a.invalidate()
	}
	window, err := ui.OpenWindow(a.app, app.Config{
		Title: i18n.T("edit_note"), Icon: windowIcon(), OnCloseRequest: a.subWindowClose, Width: 480, Height: 320,
		// The placeholder promises Ctrl+Enter to save and Esc to cancel.
		OnKey: func(ke gfx.KeyEvent) gfx.EventResult {
			if ke.Release {
				return gfx.EventResult{}
			}
			if ke.Key == gfx.KeyEscape {
				model.Close()
				return gfx.EventResult{Handled: true}
			}
			if ke.Key == gfx.KeyEnter && ke.Modifiers&gfx.ModifierControl != 0 {
				if model.OnSave != nil {
					model.OnSave(model.Text)
				}
				model.Close()
				return gfx.EventResult{Handled: true}
			}
			return gfx.EventResult{}
		},
	}, ui.PageConfig{View: model.Page, Theme: a.theme})
	if err != nil {
		log.Printf("xclip: note window: %v", err)
		return
	}
	model.Close = window.Close
}

// onSettingsSaved re-registers the hotkeys and refreshes the UI after a
// settings change (language switch, toggle flips).
func (a *App) onSettingsSaved() {
	for _, stop := range a.hotkeys {
		stop()
	}
	a.hotkeys = nil
	a.registerHotkeys()
	a.applyPipelineSettings()
	a.settings = LoadSettings(a.Store)
	// The settings model keeps its OWN pointer to the Settings it edits, and
	// re-seeds its switch states from it once (NewSettingsModel). Replacing
	// a.settings alone left that pointer on the superseded object, so a
	// re-opened settings window rendered (and could write back) stale values —
	// a privacy kind switched off came back on. Re-point the model at the
	// reloaded settings and let it re-seed.
	if a.settingsModel != nil {
		a.settingsModel.Store = a.settings
		a.settingsModel.Rebase()
	}
	a.main.Settings = a.settings
	a.main.SplitView = a.settings.SplitView
	a.refreshTheme()
	// The sub-window titles were rendered when the windows opened: a language
	// switch has to re-render them too, or the title bar keeps the old language
	// while everything in the window has moved on.
	for win, title := range map[*app.Window]string{
		a.settingsWindow: i18n.T("settings"),
		a.aboutWindow:    i18n.T("settings_about"),
		a.emojiWindow:    i18n.T("emoji_panel"),
		a.tagWindow:      i18n.T("tag_manager"),
	} {
		if win != nil {
			_ = win.SetTitle(title)
		}
	}
	// Only a change the network stack actually reads justifies tearing down a
	// running sync cycle and the MQTT session.
	if sig := a.networkSignature(LoadSecrets()); sig != a.networkSig {
		a.wireNetwork()
	}
	a.main.Refresh()
	a.invalidate()
}

// applyPipelineSettings pushes the settings' behavioural flags into the
// capture pipeline (dedup, persistence) — the toggles are only real when the
// pipeline reads them.
func (a *App) applyPipelineSettings() {
	if a.Pipeline == nil || a.settings == nil {
		return
	}
	// The history cap: read, saved and reset by the settings, never applied
	// until now — the persisted history grew without bound.
	a.Pipeline.ApplySettings(
		a.settings.Dedup,
		a.settings.Persistence,
		a.settings.MaxHistory,
		clipops.SensitiveInfo{
			Enabled:     a.settings.PrivacyProtection,
			Kinds:       a.settings.PrivacyKinds,
			CustomRules: a.settings.PrivacyCustomRules,
		},
	)
}

// ownWrite runs a clipboard write XClip makes itself, bracketing it for the
// watcher: the echo is not captured, and a failed write leaves no mark behind
// to swallow the user's next copy.
func (a *App) ownWrite(write func() error) error {
	if a.Watcher != nil {
		a.Watcher.MarkOwnWrite()
	}
	err := write()
	if a.Watcher != nil {
		a.Watcher.OwnWriteDone(err == nil)
	}
	return err
}

func (a *App) quit() {
	a.releaseSyncAwake()
	a.Watcher.Stop()
	// Stop the network stack before the window goes: the update hand-off runs
	// this quit and then waits for the process to exit so the installer can
	// overwrite xclip.exe, and an in-flight sync cycle or a live MQTT session
	// torn down mid-write is best avoided. Both are idempotent.
	if a.Sync != nil {
		a.Sync.Stop()
		a.Sync = nil
	}
	if a.MQTT != nil {
		_ = a.MQTT.Close()
		a.MQTT = nil
	}
	for _, stop := range a.hotkeys {
		stop()
	}
	if a.app != nil {
		a.app.Quit()
	}
	// The recovery loop re-arms itself through a.app.PostAfter; nil the handle
	// so a tick already queued finds nothing to re-arm.
	a.app = nil
	a.application = nil
	// Close the database explicitly: the WAL/-shm handles otherwise ride to
	// process exit, and the update hand-off overwrites xclip.exe right after
	// quit returns.
	if a.Store != nil {
		_ = a.Store.Close()
		a.Store = nil
	}
}

// registerHotkeys binds the global shortcuts from the settings.
func (a *App) registerHotkeys() {
	bind := func(shortcut, action string, fn func()) {
		gs, err := parseHotkey(shortcut)
		if err != nil {
			log.Printf("xclip: hotkey %q: %v", shortcut, err)
			return
		}
		stop, err := app.RegisterGlobalShortcut(gs, fn)
		if err != nil {
			// A second App in one process (tests) hits Win32's
			// "hot key already registered"; the first registration stays.
			log.Printf("xclip: register %s: %v", action, err)
			return
		}
		a.hotkeys = append(a.hotkeys, stop)
	}
	bind(a.settings.OpenHotkey, "open", a.toggleMain)
	bind(a.settings.SearchHotkey, "search", func() { a.toggleMain(); a.main.Search = ""; a.main.Refresh(); a.invalidate() })
	// Sequential paste: queue the visible list's ids, paste them in order.
	bind(a.settings.SequentialHotkey, "sequential", a.sequentialPaste)
	bind(a.settings.PlainPasteHotkey, "plain", func() { a.sequentialPastePlain() })
	// Quick paste: modifier + digit 1-0 pastes list row N-1 directly. A
	// disabled modifier must register nothing: parseHotkey("+1") accepts the
	// bare digit, which would steal 1-0 from every application.
	for i := range clipops.QuickPasteKeys {
		idx := i
		key := clipops.QuickPasteKeys[i]
		if _, ok := clipops.QuickPasteIndex(a.settings.QuickPasteModifier, key); !ok {
			continue
		}
		gs, err := parseHotkey(quickPasteModifierPrefix(a.settings.QuickPasteModifier) + "+" + key)
		if err != nil {
			continue
		}
		stop, err := app.RegisterGlobalShortcut(gs, func() { a.quickPaste(idx) })
		if err != nil {
			continue
		}
		a.hotkeys = append(a.hotkeys, stop)
	}
}

// quickPasteModifierPrefix maps the setting to the shortcut's modifier word.
func quickPasteModifierPrefix(modifier string) string {
	switch modifier {
	case "ctrl", "control":
		return "Ctrl"
	case "alt", "option":
		return "Alt"
	case "shift":
		return "Shift"
	case "win", "command", "meta", "super":
		return "Super"
	default:
		return ""
	}
}

// quickPaste pastes the entry at list index idx (quick-paste shortcut). It runs
// the same chain as a row activation, so the paste-method settings decide
// whether a Ctrl+V is simulated: it used to send one whenever ClickCopyOnly was
// off, even with AutoPaste off, and it applied the post-paste policies after a
// failed write-back.
func (a *App) quickPaste(idx int) {
	if a.main == nil || idx < 0 || idx >= len(a.main.Entries) {
		return
	}
	e := a.main.Entries[idx]
	if err := a.main.CopyEntry(e); err != nil {
		return
	}
	a.main.AfterPaste(e)
	a.hideMain()
}

// sequentialPaste queues the visible entries and pastes them in order
// (XClip's sequential mode: one Alt+V press pastes the next item).
func (a *App) sequentialPaste() {
	// Sequential mode off: Alt+V pastes the newest entry once (the
	// queue is the mode's deliverable, the review's important #8).
	if a.settings != nil && !a.settings.SequentialMode {
		a.pasteLatestPlain()
		return
	}
	if a.seqQueue == nil {
		a.seqQueue = &clipops.SeqQueue{}
	}
	if a.seqQueue.Len() == 0 {
		// First press: queue everything currently shown, newest first.
		for _, e := range a.main.Entries {
			a.seqQueue.IDs = append(a.seqQueue.IDs, e.ID)
		}
	}
	a.pasteNextSequential(false)
}

func (a *App) sequentialPastePlain() {
	// XClip's plain hotkey pastes the LATEST entry as plain text; the queue
	// path stays on Alt+V (sequential mode).
	a.pasteLatestPlain()
}

func (a *App) pasteNextSequential(plain bool) {
	if a.seqQueue == nil {
		a.seqQueue = &clipops.SeqQueue{}
	}
	if a.seqPaster == nil {
		// No MarkOwn here: every clipboard writer already brackets its own
		// write, and a second mark would outlast the echo it belongs to.
		a.seqPaster = &clipops.SeqPaster{Store: a.Store, Plat: a.Plat, Plain: plain}
	}
	a.seqPaster.Plain = plain
	if !a.seqPaster.PasteNext(a.seqQueue) {
		return
	}
	a.playPasteSound()
	a.main.Refresh()
	a.invalidate()
	a.hideMain()
}

// pasteLatestPlain is XClip's paste_latest (the plain hotkey's real meaning):
// the newest entry goes to the clipboard as plain text, with the post-paste
// policies. It does not touch the sequential queue.
func (a *App) pasteLatestPlain() {
	if a.main == nil || len(a.main.Entries) == 0 {
		return
	}
	e := a.main.Entries[0]
	if err := clipops.Paste(a.Plat, a.Store, e, true, a.settings != nil && a.settings.AutoPaste); err != nil {
		return
	}
	a.main.AfterPaste(e)
	a.invalidate()
	a.hideMain()
}

// parseHotkey turns "Alt+C" / "Ctrl+Shift+V" into a GlobalShortcut.
func parseHotkey(s string) (app.GlobalShortcut, error) {
	var gs app.GlobalShortcut
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '+' || r == '-' })
	if len(parts) == 0 {
		return gs, fmt.Errorf("empty hotkey")
	}
	key := parts[len(parts)-1]
	if key == "" {
		return gs, fmt.Errorf("no key in %q", s)
	}
	for _, mod := range parts[:len(parts)-1] {
		switch strings.ToLower(mod) {
		case "ctrl", "control":
			gs.Modifiers |= gfx.ModifierControl
		case "alt", "option":
			gs.Modifiers |= gfx.ModifierAlt
		case "shift":
			gs.Modifiers |= gfx.ModifierShift
		case "super", "win", "cmd", "command":
			gs.Modifiers |= gfx.ModifierMeta
		default:
			return gs, fmt.Errorf("unknown modifier %q", mod)
		}
	}
	gs.Key = strings.ToLower(key)
	return gs, nil
}

// trayIcon is the tray/status icon: the project logo at 32px (the platform
// scales it to its bar). StatusIcon wants straight RGBA.
//
//go:embed tray-icon.png
var trayIconPNG []byte

//go:embed window-icon.png
var windowIconPNG []byte

// windowIcon is the window's taskbar/titlebar icon: the project logo at 256px
// (sharp where the desktop shows it large). app.Config.Icon wants straight RGBA.
func windowIcon() app.WindowIcon {
	img, _, err := image.Decode(bytes.NewReader(windowIconPNG))
	if err != nil {
		return app.WindowIcon{}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rgba := make([]byte, 0, w*h*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			rgba = append(rgba, c.R, c.G, c.B, c.A)
		}
	}
	return app.WindowIcon{Size: w, RGBA: rgba}
}

func trayIcon() app.StatusIcon {
	img, _, err := image.Decode(bytes.NewReader(trayIconPNG))
	if err != nil {
		return app.StatusIcon{}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rgba := make([]byte, 0, w*h*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			rgba = append(rgba, c.R, c.G, c.B, c.A)
		}
	}
	return app.StatusIcon{Size: w, RGBA: rgba}
}

// userDataDir is XClip's data directory: %APPDATA%/xclip on Windows,
// ~/Library/Application Support/xclip on macOS, ~/.local/share/xclip elsewhere.
func userDataDir() (string, error) {
	base, err := appDataDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "xclip")
	return dir, nil
}
