// Package platwin is the platform-gap layer: the Win32 capabilities Viva's
// public API does not expose yet (clipboard-HTML read, synthetic paste keys,
// programmatic window move, foreground-app tracking), behind interfaces so
// every caller — and every test — runs against a fake.
//
// Windows implementation: ebitengine/purego calling user32/psapi directly
// (no cgo). Other platforms: no-op fakes, so the app still runs headless.
package platwin

// ForegroundApp reports the application whose window is in the foreground,
// the way XClip's window_tracker.rs does: the foreground window's process
// image name and path, or not-ok when it is XClip itself, a system surface
// (taskbar, shell, switcher) or unresolvable.
type ForegroundApp interface {
	// Source returns (appName, appPath, ok). appName is the process image
	// file name (e.g. "notepad.exe"); appPath its full path. ok is false
	// when the foreground window belongs to us, the shell, or nothing.
	Source() (name string, path string, ok bool)
}

// PasteInput sends synthetic keystrokes to the focused application
// (XClip's windows_ext SendInput path): ctrlKey chooses Ctrl+V (paste with
// format) or bare V (plain paste).
type PasteInput interface {
	Paste(ctrlKey bool) error
}

// WindowMover puts a window somewhere without the user dragging it
// (Viva's platform.WindowMover, not yet exported on *app.Window): x, y are
// the content area's top-left in physical desktop pixels.
type WindowMover interface {
	MoveTo(hwnd uintptr, x, y int)
}

// ClipboardHTMLReader reads the clipboard's CF_HTML block (Viva exposes only
// SetClipboardHTML): the fragment bytes between StartFragment/EndFragment.
type ClipboardHTMLReader interface {
	ReadHTML() (html string, ok bool)
}

// Platform bundles the four gaps. Current() returns the real thing on
// Windows and fakes elsewhere; NewFake returns an all-fake platform for
// tests and for non-Windows runs.
type Platform struct {
	Foreground ForegroundApp
	Paste      PasteInput
	Mover      WindowMover
	HTML       ClipboardHTMLReader
}

// Current picks the implementation for this machine.
func Current() Platform { return currentPlatform() }
