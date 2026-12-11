package clipops

import (
	"xclip/internal/platwin"
	"xclip/internal/store"
)

// SeqQueue is the sequential-paste queue: entry ids in paste order
// (XClip's paste_queue.rs PasteQueue).
type SeqQueue struct {
	IDs []int64
}

// Next pops the queue's head.
func (q *SeqQueue) Next() (int64, bool) {
	if len(q.IDs) == 0 {
		return 0, false
	}
	id := q.IDs[0]
	q.IDs = q.IDs[1:]
	return id, true
}

// Len is how many items remain.
func (q *SeqQueue) Len() int { return len(q.IDs) }

// SeqPaster runs the sequential-paste chain: write the entry back, bump its
// use, and send the simulated keystroke — one item at a time (XClip's
// PASTE_LOCK serialises; the queue is drained by one caller at a time).
type SeqPaster struct {
	Store *store.Store
	Plat  platwin.Platform
	// Plain forces the plain-text flavour (the plain-paste hotkey).
	Plain bool
	// MarkOwn suppresses the watcher's echo of the write-back.
	MarkOwn func()
}

// PasteNext pastes the queue's head; false when the queue is empty or the
// entry is gone.
func (p *SeqPaster) PasteNext(q *SeqQueue) bool {
	id, ok := q.Next()
	if !ok {
		return false
	}
	e, err := p.Store.Get(id)
	if err != nil {
		return p.PasteNext(q) // gone: skip to the next
	}
	if err := Paste(p.Plat, p.Store, e, p.Plain, true); err != nil {
		return false
	}
	if p.MarkOwn != nil {
		p.MarkOwn()
	}
	return true
}

// QuickPasteKeys are the digit keys of the quick-paste shortcuts, in order
// (XClip's QUICK_PASTE_KEYS).
var QuickPasteKeys = []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"}

// QuickPasteIndex maps a modifier + digit key to a list index (0-9), or
// false when the modifier is disabled or the key is not a quick-paste key.
func QuickPasteIndex(modifier, key string) (int, bool) {
	switch modifier {
	case "ctrl", "control", "alt", "option", "shift", "win", "command", "meta", "super":
	default:
		return -1, false
	}
	for i, k := range QuickPasteKeys {
		if k == key {
			return i, true
		}
	}
	return -1, false
}

var _ = store.Entry{}
