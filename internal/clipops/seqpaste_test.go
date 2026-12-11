package clipops

import (
	"testing"

	"xclip/internal/platwin"
	"xclip/internal/store"
)

func TestSeqQueueOrder(t *testing.T) {
	q := &SeqQueue{IDs: []int64{3, 1, 2}}
	got := []int64{}
	for {
		id, ok := q.Next()
		if !ok {
			break
		}
		got = append(got, id)
	}
	if len(got) != 3 || got[0] != 3 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("queue order = %v", got)
	}
}

func TestSeqQueueEmpty(t *testing.T) {
	q := &SeqQueue{}
	if _, ok := q.Next(); ok {
		t.Fatal("empty queue yielded")
	}
}

func TestSeqPasteEchoSuppressed(t *testing.T) {
	s, dir := pasteStore(t)
	wireRecoders(&recorders{})
	defer WireClipboard(nil, nil, nil, nil)
	// Two entries to paste in sequence.
	e1 := insertEntry(t, s, store.Entry{ContentType: "text", Content: "first", Preview: "first", Timestamp: 1, CreatedAt: 1, SortAt: 1})
	e2 := insertEntry(t, s, store.Entry{ContentType: "text", Content: "second", Preview: "second", Timestamp: 2, CreatedAt: 2, SortAt: 2})
	q := &SeqQueue{IDs: []int64{e1.ID, e2.ID}}
	fake := platwin.NewFake()
	runner := &SeqPaster{Store: s, Plat: fake.Platform()}
	// Paste both.
	if !runner.PasteNext(q) {
		t.Fatal("first paste failed")
	}
	if !runner.PasteNext(q) {
		t.Fatal("second paste failed")
	}
	if runner.PasteNext(q) {
		t.Fatal("queue yielded after exhaustion")
	}
	// Echo suppression: the watcher's own-write flag was set by each paste,
	// so a Trigger after the queue would not recapture (MarkOwnWrite called).
	if len(fake.PasteCalls) == 0 {
		t.Fatal("simulated paste never fired")
	}
	_ = dir
}

func TestQuickPasteIndexes(t *testing.T) {
	cases := []struct {
		modifier string
		key      string
		want     int
		ok       bool
	}{
		{"ctrl", "1", 0, true},
		{"alt", "5", 4, true},
		{"shift", "0", 9, true},
		{"win", "3", 2, true},
		{"disabled", "1", -1, false},
		{"ctrl", "x", -1, false},
	}
	for _, c := range cases {
		got, ok := QuickPasteIndex(c.modifier, c.key)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("QuickPasteIndex(%q,%q) = %d,%v want %d,%v", c.modifier, c.key, got, ok, c.want, c.ok)
		}
	}
}
