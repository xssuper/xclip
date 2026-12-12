package clipops

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"xclip/internal/stablehash"
	"xclip/internal/store"
	"xclip/internal/thumbs"
)

// CaptureKind says what the clipboard held.
type CaptureKind int

const (
	CaptureText CaptureKind = iota
	CaptureRichText
	CaptureImage
	CaptureFiles
)

// CaptureInput is one clipboard event, as the listener reads it.
type CaptureInput struct {
	Kind          CaptureKind
	Text          string
	HTML          string
	ImageBytes    []byte
	ImagesExt     string
	Files         []string
	SourceApp     string
	SourceAppPath string
	Timestamp     int64
}

// Pipeline turns clipboard events into stored entries. Ported from
// pipeline.rs: Discovery (classify + preview) → Transformation (line
// endings, image externalisation) → Dedup (merge into an existing entry) →
// Persistence (DB row, or session history when persistence is off).
type Pipeline struct {
	// MaxHistory caps the persisted history (0 = unbounded); trim() applies it.
	MaxHistory int
	Store      *store.Store
	DataDir    string
	Dedup      bool
	Persistent bool // default true; false = session-only history
	// Privacy tags sensitive content (XClip's privacy_protection settings).
	Privacy SensitiveInfo

	// session holds session-only entries in memory, as XClip's SessionHistory
	// does (capped at 500, oldest evicted). mu guards it and sessionSeq: the
	// watcher appends captures on its own goroutine while the window reads and
	// edits the list.
	session []*store.Entry
	// sessionSeq mints the negative ids of session entries, monotonically.
	sessionSeq int64
	mu         sync.Mutex
}

const sessionCap = 500

// policies is one consistent snapshot of the capture settings. The settings
// page writes them on the UI thread while the watcher's worker reads them, so
// both sides go through p.mu.
type policies struct {
	dedup      bool
	persistent bool
	maxHistory int
	privacy    SensitiveInfo
}

func (p *Pipeline) snapshot() policies {
	p.mu.Lock()
	defer p.mu.Unlock()
	return policies{p.Dedup, p.Persistent, p.MaxHistory, p.Privacy}
}

// ApplySettings replaces the capture policies (the settings page's save path)
// and applies a lowered history cap at once: trim used to run only in the
// insert path, so lowering 记录上限 in Settings left the excess rows in the
// store until the next capture.
func (p *Pipeline) ApplySettings(dedup, persistent bool, maxHistory int, privacy SensitiveInfo) {
	p.mu.Lock()
	p.Dedup, p.Persistent, p.MaxHistory, p.Privacy = dedup, persistent, maxHistory, privacy
	p.mu.Unlock()
	// Trim outside the lock: trim takes no lock of its own (it only talks to
	// the store and deletes attachment files), and holding p.mu across a
	// multi-row DELETE would stall the watcher's captures behind it.
	// TrimTo is a no-op when the store already holds at most maxHistory rows,
	// so a raised or unchanged cap deletes nothing.
	if p.Store != nil {
		p.trim(maxHistory)
	}
}

// Capture runs one clipboard event through the pipeline. merged reports
// whether the result updated an existing entry instead of creating one.
func (p *Pipeline) Capture(in CaptureInput) (store.Entry, bool, error) {
	if emptyCapture(in) {
		return store.Entry{}, false, nil
	}
	cfg := p.snapshot()
	entry, err := p.discover(in)
	if err != nil {
		return store.Entry{}, false, err
	}
	p.transform(&entry, in, cfg)
	merged, err := p.dedup(&entry, cfg)
	if err != nil {
		return store.Entry{}, false, err
	}
	if err := p.persist(&entry, merged, in, cfg); err != nil {
		return store.Entry{}, false, err
	}
	return entry, merged, nil
}

// discover classifies the clipboard content and builds the preview
// (DiscoveryStage).
func (p *Pipeline) discover(in CaptureInput) (store.Entry, error) {
	contentType, content, html := "", in.Text, (*string)(nil)
	switch in.Kind {
	case CaptureRichText:
		linePlain := NormalizeLineEndings(in.Text)
		content = linePlain
		h := in.HTML
		html = &h
		contentType = "rich_text"
	case CaptureImage:
		contentType = "image"
		content = ""
	case CaptureFiles:
		content = strings.Join(in.Files, "\n")
		if len(in.Files) == 1 {
			path := in.Files[0]
			switch strings.ToLower(filepath.Ext(path)) {
			case ".gif":
				contentType = "image"
			case ".png", ".jpg", ".jpeg", ".bmp", ".webp":
				contentType = "image"
			case ".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".webm":
				contentType = "video"
			default:
				contentType = "file"
			}
		} else {
			contentType = "file"
		}
	default:
		contentType = DetectContentType(in.Text)
	}
	preview := BuildEntryPreview(contentType, content, html)
	isExternal := (contentType == "file" || contentType == "video" || contentType == "image") &&
		!strings.HasPrefix(content, "data:")
	entry := store.Entry{
		ContentType: contentType,
		Content:     content,
		HTMLContent: html,
		SourceApp:   in.SourceApp,
		Timestamp:   in.Timestamp,
		CreatedAt:   in.Timestamp,
		SortAt:      in.Timestamp,
		Preview:     preview,
		IsExternal:  isExternal,
	}
	// The capturing app's full path: watch.go fills it from Foreground.Source(),
	// and the spreadsheet-style source check matches on it. Dropping it here
	// left the column NULL forever and that branch dead in production.
	if in.SourceAppPath != "" {
		path := in.SourceAppPath
		entry.SourceAppPath = &path
	}
	return entry, nil
}

// transform normalises line endings and externalises images
// (TransformationStage, minus the settings-driven app policies and privacy
// tagging that P2 adds).
func (p *Pipeline) transform(e *store.Entry, in CaptureInput, cfg policies) {
	e.Content = NormalizeLineEndings(e.Content)
	storageRoot := p.DataDir
	if !cfg.persistent {
		storageRoot = store.SessionRoot(p.DataDir)
	}
	if in.Kind == CaptureImage && len(in.ImageBytes) > 0 {
		ext := store.ImageExtensionFromMagic(in.ImageBytes)
		if ext == "" {
			ext = normaliseImageExt(in.ImagesExt)
		}
		path, err := store.WriteAttachment(filepath.Join(storageRoot, "attachments"), in.ImageBytes, ext)
		if err != nil {
			// Without this the entry is stored with Content="" and IsExternal=true:
			// every later paste and thumbnail fails silently.
			log.Printf("clipops: write image attachment: %v", err)
		} else {
			e.Content = path
			e.IsExternal = true
			e.ImageHash = int64(stablehash.Bytes(in.ImageBytes))
		}
		return
	}
	if in.Kind == CaptureFiles && e.ContentType == "image" && len(in.Files) == 1 {
		src := in.Files[0]
		if !strings.HasPrefix(src, filepath.Join(storageRoot, "attachments")) {
			if data, err := os.ReadFile(src); err == nil && len(data) > 0 && len(data) <= 64*1024*1024 {
				ext := strings.TrimPrefix(filepath.Ext(src), ".")
				path, err := store.WriteAttachment(filepath.Join(storageRoot, "attachments"), data, normaliseImageExt(ext))
				if err == nil {
					e.Content = path
					e.IsExternal = true
					e.ImageHash = int64(stablehash.Bytes(data))
				}
			}
		}
	}
	// Privacy: sensitive text gets the "sensitive" tag (XClip's step).
	if cfg.privacy.Enabled && IsTextType(e.ContentType) && ContainsSensitiveInfo(e.Content, cfg.privacy) {
		if !containsTag(e.Tags, "sensitive") {
			e.Tags = append(e.Tags, "sensitive")
			// Stamp the tag clock: the sync cursor selects on tags_updated_at, so
			// a tag added here without one never reached another device.
			e.TagsUpdatedAt = nowMillis()
		}
	}
}

func containsTag(tags []string, tag string) bool {
	for _, t := range tags {
		if t == tag {
			return true
		}
	}
	return false
}

func normaliseImageExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "gif":
		return "gif"
	case "jpg", "jpeg":
		return "jpg"
	case "webp":
		return "webp"
	case "bmp":
		return "bmp"
	default:
		return "png"
	}
}

// ContentMatches is pipeline.rs's matcher: same kind (or both text family) and
// equal normalised content; rich_text pairs also compare HTML. Exported so the
// importers dedup by the same rule the capture path uses.
func ContentMatches(content, kind string, html *string, oldContent, oldKind string, oldHTML *string) bool {
	compatible := kind == oldKind || (IsTextType(kind) && IsTextType(oldKind))
	if !compatible {
		return false
	}
	if NormalizeLineEndings(content) != NormalizeLineEndings(oldContent) {
		return false
	}
	if kind == "rich_text" && oldKind == "rich_text" {
		switch {
		case html == nil && oldHTML == nil:
			return true
		case html != nil && oldHTML != nil:
			return NormalizeLineEndings(*html) == NormalizeLineEndings(*oldHTML)
		default:
			return false
		}
	}
	return true
}

// DuplicateInLibrary reports whether the library already holds an entry a
// capture of (content, kind, html) would merge into. The importers use it so
// "already there" means the same thing for an imported row as for a capture —
// the text family counts as one kind, and a lookup that fails is an error, not
// a licence to insert a duplicate.
func DuplicateInLibrary(s *store.Store, content, kind string, html *string) (bool, error) {
	id, err := s.FindByContent(content, kind)
	if err != nil {
		return false, err
	}
	if id != 0 {
		return true, nil
	}
	if !IsTextType(kind) {
		return false, nil
	}
	ids, err := s.FindTextCandidates(content)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		old, err := s.Get(id)
		if err != nil {
			continue
		}
		if ContentMatches(content, kind, html, old.Content, old.ContentType, old.HTMLContent) {
			return true, nil
		}
	}
	return false, nil
}

// matchSession finds a session entry the capture merges into.
func (p *Pipeline) matchSession(e *store.Entry) (store.Entry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.session) - 1; i >= 0; i-- {
		item := p.session[i]
		var oldHTML *string
		if item.HTMLContent != nil {
			h := *item.HTMLContent
			oldHTML = &h
		}
		var newHTML *string
		if e.HTMLContent != nil {
			h := *e.HTMLContent
			newHTML = &h
		}
		if ContentMatches(e.Content, e.ContentType, newHTML, item.Content, item.ContentType, oldHTML) {
			return *item, true
		}
	}
	return store.Entry{}, false
}

// nextSessionID is a monotonic negative id: same-millisecond captures never
// collide (XClip's -timestamp/1000 did). The caller holds p.mu.
func (p *Pipeline) nextSessionID() int64 {
	p.sessionSeq--
	return p.sessionSeq
}

// preserveRICHFormat upgrades a plain re-capture onto an existing rich entry
// (pipeline.rs preserve_rich_format).
func preserveRichFormat(e *store.Entry, existing store.Entry) {
	if e.ContentType != "rich_text" && existing.ContentType == "rich_text" {
		e.ContentType = existing.ContentType
		e.HTMLContent = existing.HTMLContent
	}
}

// mergeInto folds a capture into the entry it duplicates. The per-entry state
// the user set survives, and a plain re-capture keeps the stored rich-text
// flavour (pipeline.rs preserve_rich_format).
func (p *Pipeline) mergeInto(e *store.Entry, existing store.Entry) {
	preserveRichFormat(e, existing)
	e.ID = existing.ID
	e.CreatedAt = existing.CreatedAt
	e.LastUsedAt = existing.LastUsedAt
	e.IsPinned = existing.IsPinned
	e.PinnedOrder = existing.PinnedOrder
	e.Note = existing.Note
	e.UseCount = existing.UseCount + 1
	// Per-entry configuration the user set: persist UPDATEs EVERY column, so a
	// merge that does not carry these over silently clears them — copying the
	// same text again used to wipe the entry's hotkey and reset tags_updated_at
	// (which also broke the TagEditsSince cursor).
	e.ItemHotkey = existing.ItemHotkey
	e.ItemHotkeyGlobal = existing.ItemHotkeyGlobal
	e.MoveToGroupHotkey = existing.MoveToGroupHotkey
	e.MoveToGroupHotkeyGlobal = existing.MoveToGroupHotkeyGlobal
	// A privacy tag stamped by transform keeps its fresh clock: the sync cursor
	// selects on tags_updated_at, so overwriting it left a newly detected
	// "sensitive" tag waiting for the next unrelated tag edit.
	if e.TagsUpdatedAt == 0 {
		e.TagsUpdatedAt = existing.TagsUpdatedAt
	}
	e.Tags = mergeTags(existing.Tags, e.Tags)
}

// mergeTags is existing followed by the tags the capture added that it lacks.
func mergeTags(existing, added []string) []string {
	merged := append([]string{}, existing...)
	for _, tag := range added {
		if !containsTag(merged, tag) {
			merged = append(merged, tag)
		}
	}
	return merged
}

// dedup finds the existing entry a capture merges into (DeduplicationStage).
// In session mode the in-memory session history is matched first (XClip's
// SessionHistory path), then the database.
func (p *Pipeline) dedup(e *store.Entry, cfg policies) (bool, error) {
	if !cfg.dedup {
		return false, nil
	}
	if !cfg.persistent {
		if existing, ok := p.matchSession(e); ok {
			p.mergeInto(e, existing)
			return true, nil
		}
	}
	var existingID int64 = 0
	if IsTextType(e.ContentType) {
		ids, err := p.Store.FindTextCandidates(e.Content)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			old, err := p.Store.Get(id)
			if err != nil {
				continue
			}
			var oldHTML *string
			if old.HTMLContent != nil {
				h := *old.HTMLContent
				oldHTML = &h
			}
			var newHTML *string
			if e.HTMLContent != nil {
				h := *e.HTMLContent
				newHTML = &h
			}
			if ContentMatches(e.Content, e.ContentType, newHTML, old.Content, old.ContentType, oldHTML) {
				existingID = id
				break
			}
		}
	} else {
		id, err := p.Store.FindByContent(e.Content, e.ContentType)
		if err != nil {
			return false, err
		}
		existingID = id
	}
	if existingID == 0 {
		return false, nil
	}
	existing, err := p.Store.Get(existingID)
	if err != nil {
		return false, err
	}
	p.mergeInto(e, existing)
	return true, nil
}

// persist writes the entry: an UPDATE when merged, an INSERT otherwise, or
// the in-memory session history when persistence is off
// (PersistenceStage).
func (p *Pipeline) persist(e *store.Entry, merged bool, in CaptureInput, cfg policies) error {
	if !cfg.persistent {
		return p.persistSession(e, merged)
	}
	if merged {
		if e.ContentType == "image" {
			if e.ImageHash != 0 {
				e.ContentHash = e.ImageHash
			}
		} else if IsTextType(e.ContentType) {
			e.ContentHash = clipTextHash(e.Content)
		}
		return p.Store.Update(e)
	}
	if e.ContentType == "image" {
		e.ContentHash = e.ImageHash
	} else if IsTextType(e.ContentType) {
		e.ContentHash = clipTextHash(e.Content)
	}
	id, err := p.Store.Insert(e)
	if err != nil {
		return err
	}
	e.ID = id
	p.trim(cfg.maxHistory)
	return nil
}

// persistSession keeps the entry in the in-memory session history, updating the
// entry it merged into in place (reuse semantics).
func (p *Pipeline) persistSession(e *store.Entry, merged bool) error {
	p.mu.Lock()
	if merged {
		for i, item := range p.session {
			if item.ID == e.ID {
				updated := *e
				updated.ID = item.ID
				updated.CreatedAt = item.CreatedAt
				updated.LastUsedAt = item.LastUsedAt
				updated.IsPinned = item.IsPinned
				updated.PinnedOrder = item.PinnedOrder
				updated.UseCount = item.UseCount + 1
				p.session[i] = &updated
				*e = updated
				p.mu.Unlock()
				return nil
			}
		}
	}
	e.ID = p.nextSessionID()
	p.session = append(p.session, e)
	evicted := len(p.session) > sessionCap
	if evicted {
		p.session = p.session[1:]
	}
	*e = *p.session[len(p.session)-1]
	p.mu.Unlock()
	if evicted {
		// The evicted entry's attachment is unreachable now; without the sweep
		// it sits in the session directory until the next start.
		if _, err := p.SweepSession(nil); err != nil {
			log.Printf("clipops: sweep session: %v", err)
		}
	}
	return nil
}

// trim enforces MaxHistory: the oldest entries go first, and pinned or tagged
// ones survive (they are the ones a user marked as worth keeping). MaxHistory
// was read, saved and reset but never APPLIED, so the history grew without
// bound — XClip's max_history is a real cap.
func (p *Pipeline) trim(maxHistory int) {
	if maxHistory <= 0 {
		return
	}
	contents, err := p.Store.TrimTo(maxHistory)
	if err != nil {
		return
	}
	for _, content := range contents {
		p.dropAttachment(content)
	}
}

// dropAttachment deletes an attachment XClip wrote once no entry references it
// any more, together with its cached thumbnail: trimming rows alone left the
// data directory growing without bound. Only files under XClip's own
// attachments directories are touched — a file/video entry's content is the
// user's path, and content-addressed images can still be shared.
func (p *Pipeline) dropAttachment(content string) {
	if !p.ownsAttachment(content) {
		return
	}
	if id, err := p.Store.FindByContent(content, "image"); err != nil || id != 0 {
		return
	}
	thumbs.RemoveCached(content)
	_ = os.Remove(content)
}

func (p *Pipeline) ownsAttachment(content string) bool {
	if content == "" {
		return false
	}
	for _, root := range []string{
		filepath.Join(p.DataDir, "attachments"),
		store.SessionAttachmentsRoot(p.DataDir),
	} {
		rel, err := filepath.Rel(root, content)
		if err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// SweepSession deletes session attachments no session entry references.
func (p *Pipeline) SweepSession(keep []string) (int, error) {
	if keep == nil {
		p.mu.Lock()
		for _, item := range p.session {
			keep = append(keep, item.Content)
			if item.HTMLContent != nil {
				keep = append(keep, *item.HTMLContent)
			}
		}
		p.mu.Unlock()
	}
	return store.SweepSessionAttachments(p.DataDir, keep)
}

// SessionEntries returns the in-memory session history (newest last). The slice
// is a snapshot; the entries themselves are never mutated in place, so a
// reader holding a pointer can dereference it without the lock.
func (p *Pipeline) SessionEntries() []*store.Entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*store.Entry, len(p.session))
	copy(out, p.session)
	return out
}

// SessionUpdate replaces the session entry with the given id by fn's result
// and reports whether it found it. The copy-and-swap keeps every struct a
// reader may already hold immutable. Session ids are negative; a store UPDATE
// for one matches no row, which is why pin/tag/note/delete have to come here.
func (p *Pipeline) SessionUpdate(id int64, fn func(e store.Entry) store.Entry) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, item := range p.session {
		if item.ID == id {
			updated := fn(*item)
			updated.ID = id
			p.session[i] = &updated
			return true
		}
	}
	return false
}

// SessionDelete drops the session entry with the given id and reports whether
// it was there.
func (p *Pipeline) SessionDelete(id int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, item := range p.session {
		if item.ID == id {
			// A fresh backing array: a snapshot taken earlier keeps its own.
			p.session = append(p.session[:i:i], p.session[i+1:]...)
			return true
		}
	}
	return false
}

// clipTextHash delegates to the store's hash so dedup queries and inserts
// agree on one function (store.CalcTextHash).
func clipTextHash(content string) int64 { return store.CalcTextHash(content) }

// emptyCapture reports whether the clipboard held nothing to capture: the
// listener's empty-pasteboard case (XClip returns before building an entry).
func emptyCapture(in CaptureInput) bool {
	switch in.Kind {
	case CaptureImage:
		return len(in.ImageBytes) == 0
	case CaptureFiles:
		return len(in.Files) == 0
	default:
		return strings.TrimSpace(in.Text) == "" && strings.TrimSpace(in.HTML) == ""
	}
}
