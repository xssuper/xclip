// Package syncsvc is XClip's cloud sync engine, WebDAV provider: the device
// snapshot / op batch / head.json wire protocol of cloud_sync.rs, the delta
// index and tombstones, the snapshot scheduling rules, and the pull-merge
// that lands remote items into the local store.
package syncsvc

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"xclip/internal/store"
)

// OpBatchSize is how many items travel in one ops file (XClip's
// WEBDAV_OP_BATCH_SIZE).
const OpBatchSize = 400

// MaxSyncImageBytes is the image size ceiling for sync (XClip's constant).
const MaxSyncImageBytes = 20 * 1024 * 1024

// RemoteSnapshotLimit caps how many peer snapshots one cycle applies (XClip's
// MAX_REMOTE_SNAPSHOTS).
const RemoteSnapshotLimit = 24

// Blob thresholds and kinds (XClip's constants).
const (
	BlobThresholdContent = 12 * 1024
	BlobThresholdHTML    = 24 * 1024
	BlobKindImage        = "image"
	BlobKindContent      = "content"
	BlobKindHTML         = "html"
)

// OpSeqFloor / head rebuild interval (XClip's WEBDAV_HEAD_REBUILD_INTERVAL_SECS
// is 12 hours; the head is small and the rebuild is cheap).
// HeadRebuildIntervalSecs is XClip's WEBDAV_HEAD_REBUILD_INTERVAL_SECS
// (cloud_sync.rs:64): 5 minutes — the staleness check for a
// head that may have been corrupted or replaced.
const HeadRebuildIntervalSecs = 5 * 60

// SensitiveTags never sync (XClip's SENSITIVE_TAGS).
var sensitiveTags = []string{"sensitive", "密码", "password"}

func hasSensitiveTag(tags []string) bool {
	for _, t := range tags {
		for _, s := range sensitiveTags {
			if strings.EqualFold(t, s) {
				return true
			}
		}
	}
	return false
}

// Item is one sync wire item (XClip's CloudSyncItem; the JSON field names are
// the wire contract with xclip-mobile).
type Item struct {
	ContentType     string   `json:"content_type"`
	Content         string   `json:"content"`
	ContentHash     int64    `json:"content_hash,omitempty"`
	DeletedAt       int64    `json:"deleted_at,omitempty"`
	HTMLContent     *string  `json:"html_content,omitempty"`
	ContentBlobHash string   `json:"content_blob_hash,omitempty"`
	HTMLBlobHash    string   `json:"html_blob_hash,omitempty"`
	SourceApp       string   `json:"source_app"`
	Timestamp       int64    `json:"timestamp"`
	CreatedAt       int64    `json:"created_at,omitempty"`
	LastUsedAt      int64    `json:"last_used_at,omitempty"`
	SortAt          int64    `json:"sort_at,omitempty"`
	Preview         string   `json:"preview"`
	IsPinned        bool     `json:"is_pinned,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	UseCount        int32    `json:"use_count,omitempty"`
	PinnedOrder     int64    `json:"pinned_order,omitempty"`
	TagsUpdatedAt   int64    `json:"tags_updated_at,omitempty"`
}

// OpsBatch is one ops file's body (XClip's WebDavOpsBatch).
type OpsBatch struct {
	DeviceID  string `json:"device_id"`
	Seq       int64  `json:"seq"`
	UpdatedAt int64  `json:"updated_at"`
	Entries   []Item `json:"entries"`
}

// DeviceSnapshot is one devices/<device>.json body (XClip's
// WebDavDeviceSnapshot).
type DeviceSnapshot struct {
	DeviceID    string `json:"device_id"`
	UpdatedAt   int64  `json:"updated_at"`
	LatestOpSeq int64  `json:"latest_op_seq,omitempty"`
	Entries     []Item `json:"entries"`
}

// EntriesToItems converts local entries to wire items: the content-type
// whitelist, the prefs filter and the sensitive-tag filter, with the
// normalisation (created_at/sort_at backfill, image size ceiling) and the
// sync content hash (XClip's entries_to_sync_items + normalize_item_for_sync).
func EntriesToItems(entries []store.Entry, prefs ContentPrefs) []Item {
	var out []Item
	for _, e := range entries {
		if !cloudContentType(e.ContentType) || !prefs.Includes(e.ContentType) {
			continue
		}
		if hasSensitiveTag(e.Tags) {
			continue
		}
		item := Item{
			ContentType:   e.ContentType,
			Content:       e.Content,
			ContentHash:   0,
			HTMLContent:   e.HTMLContent,
			SourceApp:     e.SourceApp,
			Timestamp:     e.Timestamp,
			CreatedAt:     e.CreatedAt,
			LastUsedAt:    e.LastUsedAt,
			SortAt:        e.SortAt,
			Preview:       e.Preview,
			IsPinned:      e.IsPinned,
			Tags:          e.Tags,
			UseCount:      e.UseCount,
			PinnedOrder:   e.PinnedOrder,
			TagsUpdatedAt: e.TagsUpdatedAt,
		}
		before := item
		item = NormalizeItem(item)
		if item.ContentType == "" && before.ContentType != "" {
			continue // dropped by the size ceiling
		}
		item.ContentHash = ComputeSyncContentHash(item.ContentType, item.Content)
		out = append(out, item)
	}
	return out
}

// ContentPrefs is the content-type filter (uiapp.ContentPrefs is the same
// struct; syncsvc keeps its own so the engine does not import the UI).
type ContentPrefs struct {
	Text     bool `json:"text"`
	Image    bool `json:"image"`
	FilePath bool `json:"file_path"`
	Emoji    bool `json:"emoji"`
}

// Includes reports whether a content type syncs under these prefs (XClip's
// CloudSyncContentPrefs::includes_content_type).
func (p ContentPrefs) Includes(contentType string) bool {
	switch contentType {
	case "image":
		return p.Image
	case "file", "video":
		return p.FilePath
	case "emoji_sync":
		return p.Emoji
	case "text", "code", "url", "rich_text":
		return p.Text
	}
	return false
}

// hashableType is XClip's compute_sync_content_hash type match.
func hashableType(t string) bool {
	switch t {
	case "image", "text", "code", "url", "rich_text", "file", "video":
		return true
	}
	return false
}

// Widens reports whether `p` syncs a type `before` left out (a widened
// prefs forces a full re-pull of the peers' snapshots).
func (p ContentPrefs) Widens(before ContentPrefs) bool {
	return (p.Text && !before.Text) || (p.Image && !before.Image) ||
		(p.FilePath && !before.FilePath) || (p.Emoji && !before.Emoji)
}

// cloudContentType is XClip's is_cloud_clipboard_content_type.
func cloudContentType(t string) bool {
	switch t {
	case "text", "code", "url", "rich_text", "image", "file", "video", "emoji_sync":
		return true
	}
	return false
}

// NormalizeItem backfills created_at/sort_at and applies the image size
// ceiling; a nil return drops the item (XClip's normalize_item_for_sync).
func NormalizeItem(item Item) Item {
	if item.CreatedAt <= 0 {
		item.CreatedAt = item.Timestamp
	}
	if item.SortAt <= 0 {
		item.SortAt = item.Timestamp
	}
	if item.DeletedAt > 0 {
		return item
	}
	// Rich HTML inlines its local image sources as data URLs, so a peer
	// without the local files still renders (XClip's
	// rewrite_rich_html_resources_for_sync).
	if item.ContentType == "rich_text" && item.HTMLContent != nil {
		rewritten := RewriteRichHTMLResources(*item.HTMLContent)
		item.HTMLContent = &rewritten
	}
	// Images stay paths until uploaded; a missing or oversized file drops the
	// item (XClip logs and skips). File/video entries carry paths by design and
	// are not size-checked.
	if item.ContentType == "image" && !strings.HasPrefix(item.Content, "data:image/") {
		info, err := statFile(item.Content)
		if err != nil {
			return Item{} // unreadable path: drop
		}
		if info.Size() == 0 || info.Size() > MaxSyncImageBytes {
			// Zero bytes would become "data:image/png;base64," (an empty payload)
			// and upload as a blob nothing can render; TieZ drops size==0 as well.
			return Item{}
		}
	}
	return item
}

// ComputeSyncContentHash is XClip's calc_sync_content_hash: the FNV-1a
// fingerprint (offset 2166136261, prime 16777619) over the image bytes or the
// normalised text, as a signed 64-bit value; 0 for types that do not hash.
func ComputeSyncContentHash(contentType, content string) int64 {
	if !hashableType(contentType) {
		return 0
	}
	var bytes []byte
	if contentType == "image" {
		trimmed := strings.TrimSpace(content)
		if _, err := statFile(trimmed); err == nil && !strings.HasPrefix(trimmed, "data:") {
			bytes = readFile(trimmed)
			if bytes == nil {
				bytes = []byte(trimmed)
			}
		} else if _, payload, ok := strings.Cut(trimmed, ","); ok {
			decoded, err := decodeBase64Any(strings.NewReplacer("\r", "", "\n", "").Replace(payload))
			if err == nil {
				bytes = decoded
			} else {
				bytes = []byte(trimmed)
			}
		} else {
			bytes = []byte(trimmed)
		}
	} else {
		bytes = []byte(normalizeText(content))
	}
	var hash uint32 = 2166136261
	for _, b := range bytes {
		hash ^= uint32(b)
		hash *= 16777619
	}
	if hash == 0 {
		return 1
	}
	return int64(hash)
}

func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// SyncKeyFor is the delta index key: "<content_type>:<resolved hash>".
func SyncKeyFor(item Item) string {
	hash := resolvedContentHash(item)
	if hash == 0 {
		return ""
	}
	return fmt.Sprintf("%s:%d", item.ContentType, hash)
}

// resolvedContentHash is XClip's: a local image path keeps its export-time
// hash (reading the file would be too costly), everything else hashes fresh.
func resolvedContentHash(item Item) int64 {
	isLocalImage := item.ContentType == "image" && item.Content != "" && !strings.HasPrefix(item.Content, "data:")
	if isLocalImage && item.ContentHash != 0 {
		return item.ContentHash
	}
	if item.DeletedAt == 0 && item.Content != "" {
		return ComputeSyncContentHash(item.ContentType, item.Content)
	}
	if item.ContentHash != 0 {
		return item.ContentHash
	}
	return ComputeSyncContentHash(item.ContentType, item.Content)
}

// SyncDigestFor is the delta fingerprint: the 13-field meta string hashed
// like XClip's calc_text_hash (the store's stable str hash).
func SyncDigestFor(item Item) string {
	tagsJSON := "[]"
	if len(item.Tags) > 0 {
		if data, err := json.Marshal(item.Tags); err == nil {
			tagsJSON = string(data)
		}
	}
	htmlHash := int64(0)
	if item.HTMLContent != nil {
		htmlHash = store.CalcTextHash(*item.HTMLContent)
	}
	previewHash := store.CalcTextHash(item.Preview)
	sourceHash := store.CalcTextHash(item.SourceApp)
	meta := fmt.Sprintf("%d|%d|%d|%d|%d|%d|%t|%d|%d|%d|%d|%d|%d",
		resolvedContentHash(item),
		item.Timestamp,
		item.CreatedAt,
		item.LastUsedAt,
		item.SortAt,
		item.DeletedAt,
		item.IsPinned,
		item.PinnedOrder,
		item.UseCount,
		htmlHash,
		previewHash,
		sourceHash,
		store.CalcTextHash(tagsJSON),
	)
	return fmt.Sprintf("%d", store.CalcTextHash(meta))
}

// CollapseBySyncKey keeps, per sync key, the item with the newest timestamp
// (XClip's collapse_items_by_sync_key).
func CollapseBySyncKey(items []Item) map[string]Item {
	out := map[string]Item{}
	for _, item := range items {
		key := SyncKeyFor(item)
		if key == "" {
			continue
		}
		cur, ok := out[key]
		if !ok || item.Timestamp >= cur.Timestamp {
			out[key] = item
		}
	}
	return out
}

// CollectLocalIncremental diffs the local items against the pushed index:
// only digests that changed (or are new) travel (XClip's
// collect_local_incremental_items). Deltas come back sorted by timestamp.
func CollectLocalIncremental(items []Item, index map[string]string) (deltas []Item, collapsed map[string]Item) {
	collapsed = CollapseBySyncKey(items)
	keys := make([]string, 0, len(collapsed))
	for k := range collapsed {
		keys = append(keys, k)
	}
	for _, key := range keys {
		item := collapsed[key]
		digest := SyncDigestFor(item)
		if old, ok := index[key]; ok && old == digest {
			continue
		}
		deltas = append(deltas, item)
	}
	sort.SliceStable(deltas, func(i, j int) bool { return deltas[i].Timestamp < deltas[j].Timestamp })
	return deltas, collapsed
}

// ShouldPushSnapshot is XClip's should_push_webdav_snapshot plus the
// has-deltas guard: periodic snapshots fire on the interval (a first push
// when lastTS is 0); the delta-driven early push needs a PREVIOUS push
// (lastTS > 0, XClip's guard) and the 5-minute floor.
func ShouldPushSnapshot(lastTS, now int64, intervalSecs int, hasDeltas bool) bool {
	if intervalSecs <= 0 {
		return false
	}
	if lastTS <= 0 {
		return true // no snapshot yet: the first cycle pushes one
	}
	if now-lastTS >= int64(intervalSecs)*1000 {
		return true
	}
	// XClip pushes sooner when there are deltas to carry (the snapshot is the
	// only way peers see a full picture), bounded by the 5-minute floor.
	return hasDeltas && lastTS > 0 && now-lastTS >= 5*60*1000
}

// WithoutSyncKeys drops the items whose blob upload failed (their sync keys
// are not recorded as pushed, so the next snapshot retries them).
func WithoutSyncKeys(items []Item, skipped map[string]bool) []Item {
	if len(skipped) == 0 {
		return items
	}
	var out []Item
	for _, item := range items {
		if !skipped[SyncKeyFor(item)] {
			out = append(out, item)
		}
	}
	return out
}

// BlobRelPath is a blob's relative path: "<blobs>/<2-char prefix>/<kind>_<hash>.blob"
// (XClip's get_blob_path — the prefix shards the directory).
func BlobRelPath(blobsPath, kind, hash string) string {
	prefix := "xx"
	if len(hash) >= 2 {
		prefix = hash[:2]
	}
	return blobsPath + "/" + prefix + "/" + kind + "_" + hash + ".blob"
}

func statFile(path string) (os.FileInfo, error) { return os.Stat(path) }

func readFile(path string) []byte {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return data
}

func decodeBase64Any(s string) ([]byte, error) {
	if data, err := base64.StdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

// Status is the sync state the UI shows (XClip's CloudSyncStatus).
type Status struct {
	State      string // disabled | idle | syncing | error
	Running    bool
	LastSyncAt int64
	LastError  string
	Uploaded   int
	Received   int
	Skipped    int // unreadable peers' data (E2E mismatch, corrupt files)
}

// Disabled is the status of a device without sync configured.
func Disabled() Status { return Status{State: "disabled"} }

// ValidateSyncItems drops wire items the store cannot hold (XClip's
// validate_sync_items: unknown content type).
func ValidateSyncItems(items []Item) []Item {
	var out []Item
	for _, item := range items {
		if cloudContentType(item.ContentType) {
			out = append(out, item)
		}
	}
	return out
}

// ---- rich HTML resource rewrite (XClip cloud_sync.rs 621-810) ----

const (
	richImageFallbackPrefix = "<!--TIEZ_RICH_IMAGE:"
	richImageFallbackSuffix = "-->"
	maxInlineImageBytes     = 8 * 1024 * 1024
)

// RewriteRichHTMLResources inlines every local image reference in rich HTML:
// the <img src="..."> attributes and the TIEZ_RICH_IMAGE fallback comment.
func RewriteRichHTMLResources(html string) string {
	html = rewriteRichFallbackPayload(html)
	return rewriteImgSrcs(html)
}

func rewriteRichFallbackPayload(html string) string {
	start := strings.LastIndex(html, richImageFallbackPrefix)
	if start < 0 {
		return html
	}
	markerStart := start + len(richImageFallbackPrefix)
	endRel := strings.Index(html[markerStart:], richImageFallbackSuffix)
	if endRel < 0 {
		return html
	}
	markerEnd := markerStart + endRel
	payload := strings.TrimSpace(html[markerStart:markerEnd])
	if payload == "" || strings.HasPrefix(payload, "data:image/") ||
		strings.HasPrefix(payload, "http://asset.localhost/") ||
		strings.HasPrefix(payload, "https://asset.localhost/") {
		return html
	}
	dataURL := ToDataURLFromPath(payload, maxInlineImageBytes)
	if dataURL == "" {
		return html
	}
	return html[:markerStart] + dataURL + html[markerEnd:]
}

// imgSrcRE-ish: <img ... src="..." ...> with any quoting.
func rewriteImgSrcs(html string) string {
	var out strings.Builder
	i := 0
	for {
		lt := strings.Index(html[i:], "<img")
		if lt < 0 {
			out.WriteString(html[i:])
			return out.String()
		}
		lt += i
		out.WriteString(html[i:lt])
		gt := strings.Index(html[lt:], ">")
		if gt < 0 {
			out.WriteString(html[lt:])
			return out.String()
		}
		gt += lt
		tag := html[lt : gt+1]
		out.WriteString(rewriteImgSrc(tag))
		i = gt + 1
	}
}

func rewriteImgSrc(tag string) string {
	srcIdx := strings.Index(strings.ToLower(tag), "src=")
	if srcIdx < 0 {
		return tag
	}
	rest := tag[srcIdx+4:]
	quote := byte('"')
	if len(rest) > 0 && (rest[0] == '"' || rest[0] == '\'') {
		quote = rest[0]
		rest = rest[1:]
	}
	end := strings.IndexByte(rest, quote)
	if end < 0 {
		return tag
	}
	src := rest[:end]
	dataURL := richHTMLResourcePathToDataURL(src)
	if dataURL == "" {
		return tag
	}
	return tag[:srcIdx+4] + string(quote) + dataURL + tag[srcIdx+4+end:]
}

// richHTMLResourcePathToDataURL converts one absolute local path (with the
// file:// and percent-encoding forms the web layer emits) to a data URL.
func richHTMLResourcePathToDataURL(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	for _, prefix := range []string{"data:", "http://", "https://", "//", "asset:", "tauri:", "blob:"} {
		if strings.HasPrefix(value, prefix) {
			return ""
		}
	}
	pathRaw := strings.TrimPrefix(value, "file://")
	// /C:/... → C:/...
	if strings.HasPrefix(pathRaw, "/") && len(pathRaw) > 2 && pathRaw[2] == ':' {
		pathRaw = pathRaw[1:]
	}
	// Strip query/fragment, percent-decode best effort.
	if q := strings.IndexAny(pathRaw, "?#"); q >= 0 {
		pathRaw = pathRaw[:q]
	}
	pathRaw = percentDecode(pathRaw)
	if pathRaw == "" {
		return ""
	}
	isAbsolute := strings.HasPrefix(pathRaw, "/") ||
		(len(pathRaw) >= 3 && pathRaw[1] == ':' && (pathRaw[2] == '\\' || pathRaw[2] == '/'))
	if !isAbsolute {
		return ""
	}
	return ToDataURLFromPath(pathRaw, maxInlineImageBytes)
}

func percentDecode(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := hexVal(s[i+1])
			lo, ok2 := hexVal(s[i+2])
			if ok1 && ok2 {
				out.WriteByte(byte(hi<<4 | lo))
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// ToDataURLFromPath reads a file into a data URL, honouring the byte ceiling
// (XClip's to_data_url_from_path_limited; the mime comes from the magic bytes).
func ToDataURLFromPath(path string, maxBytes int) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || len(data) > maxBytes {
		return ""
	}
	mime := imageMime(data)
	return "data:image/" + mime + ";base64," + encodeBase64(data)
}
