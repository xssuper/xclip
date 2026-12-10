package platwin

import "sync"

// Fake is the test (and non-Windows) implementation: every call is recorded
// and answered from injected values.
type Fake struct {
	mu sync.Mutex

	// Source values Source returns; ok false by default.
	SourceName string
	SourcePath string
	SourceOK   bool

	// PasteCalls records each Paste argument, in order.
	PasteCalls []bool
	// PasteErr is returned by every Paste.
	PasteErr error

	// MoveCalls records each MoveTo, in order.
	MoveCalls []MoveCall

	// HTML is what ReadHTML returns.
	HTMLValue string
	HTMLOK    bool
}

// MoveCall is one recorded MoveTo.
type MoveCall struct {
	HWND uintptr
	X, Y int
}

// NewFake returns an empty fake platform.
func NewFake() *Fake { return &Fake{} }

// Platform wraps the fake as a Platform.
func (f *Fake) Platform() Platform {
	return Platform{Foreground: f, Paste: f, Mover: f, HTML: f}
}

// Source implements ForegroundApp.
func (f *Fake) Source() (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.SourceName, f.SourcePath, f.SourceOK
}

// Paste implements PasteInput.
func (f *Fake) Paste(ctrlKey bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PasteCalls = append(f.PasteCalls, ctrlKey)
	return f.PasteErr
}

// MoveTo implements WindowMover.
func (f *Fake) MoveTo(hwnd uintptr, x, y int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.MoveCalls = append(f.MoveCalls, MoveCall{HWND: hwnd, X: x, Y: y})
}

// ReadHTML implements ClipboardHTMLReader.
func (f *Fake) ReadHTML() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.HTMLValue, f.HTMLOK
}
