package clipops

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"xclip/internal/stablehash"
	"xclip/internal/store"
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
	// does (capped at 500, oldest evicted).
	session []*store.Entry
	// sessionSeq mints the negative ids of session entries, monotonically.
	sessionSeq int64
}

const sessionCap = 500

// Capture runs one clipboard event through the pipeline. merged reports
// whether the result updated an existing entry instead of creating one.
func (p *Pipeline) Capture(in CaptureInput) (store.Entry, bool, error) {
	if emptyCapture(in) {
		return store.Entry{}, false, nil
	}
	entry, err := p.discover(in)
	if err != nil {
		return store.Entry{}, false, err
	}
	p.transform(&entry, in)
	merged, err := p.dedup(&entry)
	if err != nil {
		return store.Entry{}, false, err
	}
	if err := p.persist(&entry, merged, in); err != nil {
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
func (p *Pipeline) transform(e *store.Entry, in CaptureInput) {
	e.Content = NormalizeLineEndings(e.Content)
	storageRoot := p.DataDir
	if !p.Persistent {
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
	if p.Privacy.Enabled && IsTextType(e.ContentType) && ContainsSensitiveInfo(e.Content, p.Privacy) {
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

// duplicateContentMatches is pipeline.rs's matcher: same kind (or both text
// family) and equal normalised content; rich_text pairs also compare HTML.
func duplicateContentMatches(content, kind string, html *string, oldContent, oldKind string, oldHTML *string) bool {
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

// matchSession finds a session entry the capture merges into.
func (p *Pipeline) matchSession(e *store.Entry) (int64, bool) {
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
		if duplicateContentMatches(e.Content, e.ContentType, newHTML, item.Content, item.ContentType, oldHTML) {
			return item.ID, true
		}
	}
	return 0, false
}

// nextSessionID is a monotonic negative id: same-millisecond captures never
// collide (XClip's -timestamp/1000 did).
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

// dedup finds the existing entry a capture merges into (DeduplicationStage).
// In session mode the in-memory session history is matched first (XClip's
// SessionHistory path), then the database.
func (p *Pipeline) dedup(e *store.Entry) (bool, error) {
	if !p.Dedup {
		return false, nil
	}
	if !p.Persistent {
		if id, ok := p.matchSession(e); ok {
			e.ID = id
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
			if duplicateContentMatches(e.Content, e.ContentType, newHTML, old.Content, old.ContentType, oldHTML) {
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
	e.TagsUpdatedAt = existing.TagsUpdatedAt
	if len(e.Tags) == 0 {
		e.Tags = existing.Tags
	} else {
		merged := append([]string{}, existing.Tags...)
		for _, tag := range e.Tags {
			found := false
			for _, t := range merged {
				if t == tag {
					found = true
					break
				}
			}
			if !found {
				merged = append(merged, tag)
			}
		}
		e.Tags = merged
	}
	return true, nil
}

// persist writes the entry: an UPDATE when merged, an INSERT otherwise, or
// the in-memory session history when persistence is off
// (PersistenceStage).
func (p *Pipeline) persist(e *store.Entry, merged bool, in CaptureInput) error {
	if !p.Persistent {
		if merged {
			// Update the session entry in place (reuse semantics).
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
					return nil
				}
			}
		}
		e.ID = p.nextSessionID()
		p.session = append(p.session, e)
		if len(p.session) > sessionCap {
			p.session = p.session[1:]
		}
		*e = *p.session[len(p.session)-1]
		return nil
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
	p.trim()
	return nil
}

// trim enforces MaxHistory: the oldest entries go first, and pinned or tagged
// ones survive (they are the ones a user marked as worth keeping). MaxHistory
// was read, saved and reset but never APPLIED, so the history grew without
// bound — XClip's max_history is a real cap.
func (p *Pipeline) trim() {
	if p.MaxHistory <= 0 {
		return
	}
	_, _ = p.Store.TrimTo(p.MaxHistory)
}

// SweepSession deletes session attachments no session entry references.
func (p *Pipeline) SweepSession(keep []string) (int, error) {
	if keep == nil {
		keep = nil
		for _, item := range p.session {
			keep = append(keep, item.Content)
			if item.HTMLContent != nil {
				keep = append(keep, *item.HTMLContent)
			}
		}
	}
	return store.SweepSessionAttachments(p.DataDir, keep)
}

// SessionEntries returns the in-memory session history (newest last).
func (p *Pipeline) SessionEntries() []*store.Entry { return p.session }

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
