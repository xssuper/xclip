// Package clipwatch turns clipboard-change events into captured entries:
// it reads the clipboard (files > image > rich text > text, XClip's priority),
// asks the platform for the source application, runs the capture pipeline on
// a single worker goroutine, and hands results to the UI callback.
//
// The worker model is XClip's spawn_capture_worker: a change seen while the
// worker is busy collapses into one capture of the latest value — no thread
// per message, no dropped events.
package clipwatch

import (
	"log"
	"sync"
	"time"

	"xclip/internal/clipops"
	"xclip/internal/platwin"
	"xclip/internal/store"
)

// ClipState is what the clipboard held at one instant, as the platform
// reader reports it.
type ClipState struct {
	Kind       ClipKind
	Text       string
	HTML       string
	ImageBytes []byte
	ImagesExt  string
	Files      []string
}

// ClipKind mirrors clipops.CaptureKind for the reader boundary.
type ClipKind int

const (
	ClipText ClipKind = iota
	ClipRichText
	ClipImage
	ClipFiles
)

// Reader snapshots the clipboard. The real one is built by the app (Task 9)
// from Viva's clipboard APIs plus platwin's CF_HTML reader; tests inject one.
type Reader func() ClipState

// Sequence reports a monotonic clipboard-change counter (Windows'
// GetClipboardSequenceNumber); 0 when the platform has none (the watcher then
// relies on MarkOwnWrite alone).
type Sequence func() int64

// Watcher captures clipboard changes.
type Watcher struct {
	pipeline *clipops.Pipeline
	plat     platwin.Platform
	onData   func(store.Entry, bool)

	read    Reader
	seq     Sequence
	lastSeq int64

	// XClip's own clipboard writes. ownPending says one is in flight;
	// ownBefore/ownAfter bracket it on the platform's change counter, so a
	// doubled or coalesced mark can never swallow the user's next real copy
	// the way a one-shot boolean did.
	ownPending bool
	ownBefore  int64
	ownAfter   int64

	// worker coalesces captures: pending says a capture is queued; the worker
	// loop drains one at a time and re-reads the clipboard when it runs, so a
	// burst of changes yields one capture of the latest state.
	mu          sync.Mutex
	paused      bool
	lastPayload string
	pending     bool
	running     chan struct{}
	done        chan struct{}
	stopped     bool
	skipInitial bool
	wg          sync.WaitGroup
}

// New builds a watcher. onData runs on the worker goroutine (not the window
// thread): callers hand results to the UI with their own Post/Invalidate.
func New(p *clipops.Pipeline, plat platwin.Platform, onData func(store.Entry, bool)) *Watcher {
	return &Watcher{
		pipeline: p,
		plat:     plat,
		onData:   onData,
		running:  make(chan struct{}, 1),
		done:     make(chan struct{}),
		read:     func() ClipState { return ClipState{} },
	}
}

// SetClipboard installs the clipboard reader.
func (w *Watcher) SetClipboard(r Reader) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.read = r
}

// SetSequence installs the change-sequence source.
func (w *Watcher) SetSequence(s Sequence) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seq = s
}

// MarkOwnWrite records that XClip is about to write the clipboard itself (a
// paste), so the change it produces is not captured (XClip's is_own_write).
// OwnWriteDone closes the bracket the write opened.
func (w *Watcher) MarkOwnWrite() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ownPending = true
	w.ownAfter = 0
	if w.seq != nil {
		w.ownBefore = w.seq()
	}
}

// OwnWriteDone closes the bracket MarkOwnWrite opened. A failed write leaves
// nothing of XClip's on the clipboard, so its mark is dropped instead of
// waiting to suppress the user's next copy.
func (w *Watcher) OwnWriteDone(ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ownPending {
		return
	}
	if !ok {
		w.ownPending = false
		return
	}
	if w.seq != nil {
		w.ownAfter = w.seq()
	}
}

// Start registers the platform clipboard listener and captures the current
// clipboard once. Calling Start after Stop restarts the worker.
func (w *Watcher) Start() error {
	w.mu.Lock()
	// Retire a live loop first: Start->Start without Stop left the old worker
	// blocked on its own (now unreachable) done channel, so Stop's wg.Wait only
	// returned once the NEXT event woke it.
	if !w.stopped {
		close(w.done)
		w.stopped = true
	}
	w.mu.Unlock()
	w.wg.Wait()
	w.mu.Lock()
	w.stopped = false
	w.done = make(chan struct{})
	skip := w.skipInitial
	w.skipInitial = false
	w.mu.Unlock()
	w.wg.Add(1)
	go w.loop()
	// Capture whatever is already on the clipboard at startup (XClip does),
	// unless the caller skipped it (tests: the process clipboard carries the
	// previous test's content).
	if !skip {
		w.Trigger()
	}
	return nil
}

// SkipInitial makes the next Start skip the startup capture.
func (w *Watcher) SkipInitial() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.skipInitial = true
}

// Stop ends the worker. Idempotent.
func (w *Watcher) Stop() {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	w.stopped = true
	close(w.done)
	w.mu.Unlock()
	w.wg.Wait()
}

// SetPaused flips the recording pause (XClip's CLIPBOARD_MONITOR_PAUSED):
// while paused, triggers capture nothing.
func (w *Watcher) SetPaused(paused bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.paused = paused
}

// Trigger queues one capture (the platform listener calls it on every
// clipboard change; tests call it directly).
func (w *Watcher) Trigger() {
	w.mu.Lock()
	if w.stopped {
		// No loop to hand the token to. A stopped watcher still honours an
		// explicit trigger by capturing inline: the headless tests stop the
		// watcher when the app releases (so its clipboard handle does not block
		// the NEXT test's paste) and then drive captures through Trigger.
		w.mu.Unlock()
		w.capture()
		return
	}
	w.pending = true
	w.mu.Unlock()
	select {
	case w.running <- struct{}{}:
	default:
	}
}

func (w *Watcher) loop() {
	defer w.wg.Done()
	for {
		select {
		case <-w.done:
			return
		case <-w.running:
		}
		for {
			w.mu.Lock()
			if !w.pending {
				w.mu.Unlock()
				break
			}
			w.pending = false
			w.mu.Unlock()
			w.capture()
			w.mu.Lock()
			stopped := w.stopped
			w.mu.Unlock()
			if stopped {
				break
			}
		}
	}
}

func (w *Watcher) capture() {
	w.mu.Lock()
	read, seqFn, paused := w.read, w.seq, w.paused
	ownPending, ownBefore, ownAfter := w.ownPending, w.ownBefore, w.ownAfter
	w.mu.Unlock()
	if paused {
		return
	}

	// One clipboard read per event: the dedup check below and the capture that
	// follows used to each call read(), decoding a large image twice.
	state := read()

	var current int64
	if seqFn != nil {
		current = seqFn()
	}

	// XClip wrote the clipboard for a paste: not a user capture. The mark is
	// bounded by the change counter instead of being one-shot, so a second
	// mark (sequential paste marks on top of the writer's own) or a coalesced
	// event cannot leave a flag behind that swallows the user's next copy.
	if ownPending {
		switch {
		case current == 0:
			// No counter to bracket the write: one-shot suppression.
			w.mu.Lock()
			w.ownPending = false
			w.mu.Unlock()
			return
		case ownAfter != 0 && current > ownAfter:
			// The clipboard moved past XClip's write: this change is the user's.
			w.mu.Lock()
			w.ownPending = false
			w.mu.Unlock()
		case ownAfter == 0 && current <= ownBefore:
			// The write has not landed yet; this event predates the mark.
		default:
			return
		}
	}

	payload := payloadOf(state)
	// Sequence dedup: an event queued while a slow capture ran carries the
	// same sequence number as the one already captured. A platform without a
	// counter (seqFn returns 0) never dedups — every event is a real change.
	if current != 0 {
		w.mu.Lock()
		same := current == w.lastSeq
		if !same {
			w.lastSeq = current
		}
		last := w.lastPayload
		w.mu.Unlock()
		// The sequence alone is not enough: a programmatic reader can change
		// the payload without the platform counter moving, so a changed payload
		// always captures (XClip drops genuine duplicates by payload hash in
		// the pipeline's dedup stage).
		if same && last == payload {
			return
		}
	}

	w.mu.Lock()
	w.lastPayload = payload
	w.mu.Unlock()
	in := clipops.CaptureInput{
		Kind:       clipops.CaptureKind(state.Kind),
		Text:       state.Text,
		HTML:       state.HTML,
		ImageBytes: state.ImageBytes,
		ImagesExt:  state.ImagesExt,
		Files:      state.Files,
		Timestamp:  time.Now().UnixMilli(),
	}
	if w.plat.Foreground != nil {
		if name, path, ok := w.plat.Foreground.Source(); ok {
			in.SourceApp = name
			in.SourceAppPath = path
		}
	}
	entry, merged, err := w.pipeline.Capture(in)
	if err != nil {
		// A failed capture (disk full, DB busy) must not vanish silently:
		// log it and keep recording.
		log.Printf("clipwatch: capture: %v", err)
		return
	}
	if w.onData == nil || entry.ContentType == "" {
		// An empty clipboard captures nothing: it must not play the capture
		// sound or refresh the list.
		return
	}
	w.onData(entry, merged)
}

// payloadOf fingerprints a clipboard state for the dedup above: kind plus
// the content's length and body (cheap; "did the clipboard change at all").
func payloadOf(state ClipState) string {
	body := state.Text
	if body == "" {
		body = state.HTML
	}
	if body == "" && len(state.Files) > 0 {
		body = state.Files[0]
	}
	if body == "" && len(state.ImageBytes) > 0 {
		// The fingerprint must distinguish two large images that share a header:
		// hash the WHOLE payload's length (and a tail sample), not the length of
		// the 64-byte prefix — otherwise every big GIF looks identical.
		body = itoaPayload(len(state.ImageBytes)) + ":" +
			string(state.ImageBytes[:min(len(state.ImageBytes), 64)]) + ":" +
			string(tailBytes(state.ImageBytes, 32))
	}
	return string(rune(state.Kind)) + ":" + itoaPayload(len(body)) + ":" + body
}

func itoaPayload(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// tailBytes returns the last n bytes (fewer when the slice is shorter).
func tailBytes(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	return b[len(b)-n:]
}
