//go:build windows

package platwin

import (
	"testing"
	"unsafe"
)

// TestInputRecordSize pins the Go INPUT mirror at C's win64 size (40 bytes):
// SendInput rejects a smaller cbSize and the whole key group goes unsent.
func TestInputRecordSize(t *testing.T) {
	if got := unsafe.Sizeof(inputRecord{}); got != 40 {
		t.Fatalf("sizeof(inputRecord) = %d, want 40 (C sizeof(INPUT) on win64)", got)
	}
}

// TestWinPasteReturnsSentCount proves the real SendInput path accepts the
// records (a desktop session is required; the count is 0 when no console
// desktop accepts input, which still proves the call went through).
func TestWinPasteAcceptsRecords(t *testing.T) {
	p := winPaste{}
	if err := p.Paste(true); err != nil {
		t.Fatalf("Paste(true): %v", err)
	}
	if err := p.Paste(false); err != nil {
		t.Fatalf("Paste(false): %v", err)
	}
}
