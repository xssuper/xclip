package webdav

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is XClip's WebDAV endpoint: Basic auth, the methods the sync uses
// (GET/PUT/DELETE/MKCOL/PROPFIND), and the head.json wire format. Paths are
// relative to baseURL + basePath; an empty basePath is the server root.
type Client struct {
	baseURL  string
	user     string
	pass     string
	basePath string
	http     *http.Client
	// ctx bounds every request and every retry pause. Close cancels it, so a
	// cycle parked in the 5-minute rate-limit cooldown (or waiting on a dead
	// host) can be abandoned when the engine it belongs to is replaced.
	ctx    context.Context
	cancel context.CancelFunc
}

// NewClient builds a client. basePath is normalised (trimmed of slashes;
// empty means the server root); a trailing slash on baseURL is tolerated.
func NewClient(baseURL, user, pass, basePath string) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		user:     user,
		pass:     pass,
		basePath: strings.Trim(strings.TrimSpace(basePath), "/"),
		ctx:      ctx,
		cancel:   cancel,
		http: &http.Client{
			// 30s, where TieZ's reqwest client waits 45s: XClip's WebDAV hosts are
			// LAN/NAS-local and a 45s stall blocks a sync cycle visibly. Deliberate.
			Timeout: 30 * time.Second,
			// Only a method-preserving redirect may be followed. Go's default
			// rewrites a 301/302/303 PUT into a bodyless GET and hands back the
			// target's 200, which PutType read as "uploaded" — a snapshot
			// silently never reached the sync folder.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("webdav: too many redirects")
				}
				// req.Response is the redirect that produced this request.
				if req.Response != nil {
					switch req.Response.StatusCode {
					case http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
						return nil
					}
				}
				return http.ErrUseLastResponse
			},
		},
	}
}

// Close abandons whatever the client is doing: the request in flight fails and
// a pending retry pause ends at once. The client is unusable afterwards (the
// sync engine builds a new one when it is reconfigured).
func (c *Client) Close() { c.cancel() }

// Path conventions, relative to the client's base (XClip's WebDavPaths).
const (
	HeadPath     = "head.json"
	DevicesPath  = "devices"
	SettingsPath = "settings"
	OpsPath      = "ops"
	BlobsPath    = "blobs"
)

// OpsFilename is one device's op batch file name (XClip's
// webdav_ops_filename: "<device>__<seq zero-padded to 20>.json").
func OpsFilename(device string, seq int64) string {
	if seq < 0 {
		seq = 0
	}
	return fmt.Sprintf("%s__%020d.json", device, seq)
}

// urlFor joins the base, the base path and a relative path, percent-encoding
// every segment (a base path with a space must not reach the request line
// raw). Slashes inside a segment stay separators; the encoding is per
// segment so the path structure survives.
func (c *Client) urlFor(rel string) string {
	rel = strings.TrimLeft(rel, "/")
	parts := make([]string, 0, 3)
	if c.basePath != "" {
		parts = append(parts, c.basePath)
	}
	if rel != "" {
		parts = append(parts, rel)
	}
	joined := c.baseURL
	for _, p := range parts {
		segments := strings.Split(p, "/")
		for _, seg := range segments {
			joined += "/" + escapeSegment(seg)
		}
	}
	return joined
}

// urlForRoot joins the base URL and a path relative to the SERVER ROOT (the
// base path is not prepended): the base path's own segments have to be created
// there, not underneath themselves.
func (c *Client) urlForRoot(rel string) string {
	joined := c.baseURL
	for _, seg := range strings.Split(strings.Trim(rel, "/"), "/") {
		if seg == "" {
			continue
		}
		joined += "/" + escapeSegment(seg)
	}
	return joined
}

// escapeSegment percent-encodes one path segment (spaces become %20 — what a
// request line needs). It does NOT keep "/": PathEscape escapes a slash to
// %2F, which is correct here only because urlFor splits on "/" first and hands
// escapeSegment one slash-free segment at a time.
func escapeSegment(seg string) string {
	return url.PathEscape(seg)
}

// cooldownBackoff is the pause after a 429/503 (TieZ waits 5 minutes before
// retrying a rate-limited or overloaded server, so a ban is not extended).
const cooldownBackoff = 5 * time.Minute

// Do issues one request and returns the response (the caller closes the
// body). contentType may be empty. Non-2xx is not an error here: callers
// branch on the status.
func (c *Client) Do(method, rel string, body []byte, contentType string) (*http.Response, error) {
	return c.do(method, rel, body, contentType, "")
}

// do is Do with optional extra headers (PROPFIND's Depth must be set BEFORE
// the request goes out — the caller cannot set it on a sent request).
func (c *Client) do(method, rel string, body []byte, contentType, depth string) (*http.Response, error) {
	return c.doURL(method, c.urlFor(rel), body, contentType, depth)
}

// doRoot is do for a path addressed from the server root (see urlForRoot).
func (c *Client) doRoot(method, rel string, body []byte, contentType, depth string) (*http.Response, error) {
	return c.doURL(method, c.urlForRoot(rel), body, contentType, depth)
}

func (c *Client) doURL(method, rawURL string, body []byte, contentType, depth string) (*http.Response, error) {
	newReq := func() (*http.Request, error) {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(c.ctx, method, rawURL, reader)
		if err != nil {
			return nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if depth != "" {
			req.Header.Set("Depth", depth)
		}
		if c.user != "" || c.pass != "" {
			req.SetBasicAuth(c.user, c.pass)
		}
		return req, nil
	}
	// Bounded retry with exponential backoff (TieZ's webdav_send_with_retry:
	// 3 attempts on 408/500/502/504) plus a cooldown on 429/503 so a rate-
	// limiting server (坚果云) is not hammered into a longer ban. One transient
	// failure used to fail the whole sync cycle. Only idempotent-ish methods
	// retry: a PUT/GET/MKCOL/PROPFIND/DELETE replay is safe, a POST body might
	// not be (XClip issues none).
	attempts := 3
	var resp *http.Response
	var err error
	for i := 0; i < attempts; i++ {
		req, reqErr := newReq()
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err = c.http.Do(req)
		if err == nil && retryableStatus(resp.StatusCode) && i < attempts-1 {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			delay := time.Duration(1<<uint(i)) * 500 * time.Millisecond
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
				delay = cooldownBackoff // 坚果云's 5-minute ban
			}
			if waitErr := c.wait(delay); waitErr != nil {
				return nil, waitErr
			}
			continue
		}
		break
	}
	return resp, err
}

// wait pauses between retries unless the client is closed first: the cooldown
// used to be a bare time.Sleep, so a settings save could not stop the engine
// it had just replaced — the old cycle slept out its five minutes and then
// kept writing to the old server.
func (c *Client) wait(d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-c.ctx.Done():
		return errors.New("webdav: client closed")
	}
}

// retryableStatus reports whether a transient WebDAV/HTTP failure is worth
// another attempt (TieZ retries 408/500/502/504; 429/503 get the long cooldown).
func retryableStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusGatewayTimeout,
		http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return true
	}
	return false
}

// doDepth is do with a Depth header (PROPFIND).
func (c *Client) doDepth(method, rel string, body []byte, contentType, depth string) (*http.Response, error) {
	return c.do(method, rel, body, contentType, depth)
}

// EnsureCollections MKCOLs every relative collection; one that already
// exists (405/409) is a success, as XClip's ensure_webdav_directories treats
// it.
func (c *Client) EnsureCollections(rels ...string) error {
	// The base path itself ("xclip-sync" and each level above it) must exist
	// before anything under it: a strict server (Apache mod_dav) answers 409 for
	// a child of a missing parent, and a 409 was read as "already there",
	// leaving the base collection absent and every later PUT failing (TieZ's
	// ensure_webdav_directories MKCOLs the base segment by segment). Its
	// segments are addressed from the server root — under the base path they
	// would create "xclip-sync/xclip-sync".
	seenBase := map[string]bool{}
	for _, prefix := range collectionChain(c.basePath) {
		if seenBase[prefix] {
			continue
		}
		seenBase[prefix] = true
		if err := c.mkcol(prefix, true); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, rel := range rels {
		for _, prefix := range collectionChain(rel) {
			if seen[prefix] {
				continue
			}
			seen[prefix] = true
			if err := c.mkcol(prefix, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectionChain returns rel plus every ancestor collection up to the root
// ("" for the base), outermost first, so MKCOL'ing them in order creates the
// whole path.
func collectionChain(rel string) []string {
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return nil
	}
	parts := strings.Split(rel, "/")
	out := make([]string, 0, len(parts))
	for i := range parts {
		out = append(out, strings.Join(parts[:i+1], "/"))
	}
	return out
}

// mkcol creates one collection, treating "already a collection" as success and
// verifying an ambiguous 405/409 with PROPFIND (a 405 can also mean a FILE sits
// there, which TieZ's webdav_collection_exists distinguishes). root addresses
// the path from the server root instead of from the base path.
func (c *Client) mkcol(rel string, root bool) error {
	var resp *http.Response
	var err error
	if root {
		resp, err = c.doRoot("MKCOL", rel, nil, "", "")
	} else {
		resp, err = c.Do("MKCOL", rel, nil, "")
	}
	if err != nil {
		return err
	}
	code := resp.StatusCode
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	switch code {
	case http.StatusCreated, http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusMethodNotAllowed, http.StatusConflict:
		// Exists — but confirm it is a collection, not a file.
		if c.isCollection(rel, root) {
			return nil
		}
		return fmt.Errorf("webdav: MKCOL %s: %s (not a collection)", rel, resp.Status)
	}
	return fmt.Errorf("webdav: MKCOL %s: %s", rel, resp.Status)
}

// isCollection PROPFINDs rel and reports whether it is a collection. A
// PROPFIND answers 207 for a plain file as well, so the status code alone
// cannot tell: only a <resourcetype> carrying <collection/> does. A server that
// reports no resourcetype at all is taken at its word (the body is
// inconclusive, not a failure).
func (c *Client) isCollection(rel string, root bool) bool {
	var resp *http.Response
	var err error
	if root {
		resp, err = c.doRoot("PROPFIND", rel, nil, "application/xml", "0")
	} else {
		resp, err = c.doDepth("PROPFIND", rel, nil, "application/xml", "0")
	}
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false
	}
	var parsed propfindBody
	if xml.Unmarshal(data, &parsed) != nil {
		return true // unparseable body: cannot tell
	}
	reported := false
	for _, r := range parsed.Responses {
		for _, p := range r.Props {
			if p.ResourceType == nil {
				continue
			}
			reported = true
			if p.ResourceType.Collection != nil {
				return true
			}
		}
	}
	return !reported
}

// propfindResponse is one <d:response> of a multistatus body. The resourcetype
// is what separates a collection from a file (see isCollection); ListDevices
// only needs the href.
type propfindResponse struct {
	Href  string `xml:"href"`
	Props []struct {
		ResourceType *struct {
			Collection *struct{} `xml:"collection"`
		} `xml:"resourcetype"`
	} `xml:"propstat>prop"`
}

type propfindBody struct {
	Responses []propfindResponse `xml:"response"`
}

// ListDevices lists the children of a collection (PROPFIND Depth:1) and
// returns their base names — for the devices collection, the "<device>.json"
// file names. Collections (trailing slash) and the collection itself are
// skipped.
func (c *Client) ListDevices(rel string) ([]string, error) {
	resp, err := c.doDepth("PROPFIND", rel, nil, "application/xml", "1")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("webdav: PROPFIND %s: %s", rel, resp.Status)
	}
	var parsed propfindBody
	if err := xml.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("webdav: PROPFIND %s: %w", rel, err)
	}
	rel = strings.Trim(rel, "/")
	var out []string
	for _, r := range parsed.Responses {
		href := strings.Trim(r.Href, "/")
		if href == "" || strings.HasSuffix(href, "/") {
			continue // the collection itself
		}
		name := href[strings.LastIndex(href, "/")+1:]
		if name == "" {
			continue
		}
		// Only children of the requested collection count. The href
		// is server-absolute (it carries the base path), so compare
		// the href's parent segment against the collection's own
		// last segment — not the raw prefix.
		if rel != "" {
			coll := strings.Trim(rel, "/")
			collLast := coll[strings.LastIndex(coll, "/")+1:]
			cut := strings.LastIndex(href, "/")
			if cut <= 0 {
				continue // no parent: not a child of anything
			}
			hrefParent := href[:cut]
			parentLast := hrefParent[strings.LastIndex(hrefParent, "/")+1:]
			if parentLast != collLast {
				continue
			}
		}
		out = append(out, name)
	}
	return out, nil
}

// Get reads a resource's whole body. A 404 is an error.
func (c *Client) Get(rel string) ([]byte, error) {
	body, found, err := c.GetFound(rel)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("webdav: GET %s: not found", rel)
	}
	return body, nil
}

// GetFound reads a resource's body; a 404 reports found=false (head.json and
// the snapshots may legitimately not exist yet).
// Exists reports whether a resource exists (PROPFIND Depth:0; 404 is false).
func (c *Client) Exists(rel string) (bool, error) {
	resp, err := c.doDepth("PROPFIND", rel, nil, "application/xml", "0")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	switch resp.StatusCode {
	case http.StatusOK, http.StatusMultiStatus:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("webdav: PROPFIND %s: %s", rel, resp.Status)
	}
}

func (c *Client) GetFound(rel string) ([]byte, bool, error) {
	resp, err := c.Do("GET", rel, nil, "")
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	// Read one byte past the cap: hitting the cap WITH more to come means the
	// snapshot is larger than the limit, and a truncated JSON would otherwise
	// fail to parse and be reported as "corrupt or missing" (TieZ has no cap).
	const cap64 = 64 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, cap64+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > cap64 {
		return nil, false, fmt.Errorf("webdav: GET %s: larger than %d MiB", rel, cap64>>20)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return data, true, nil
	case http.StatusNotFound:
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("webdav: GET %s: %s", rel, resp.Status)
	}
}

// Put writes a resource's whole body as JSON.
func (c *Client) Put(rel string, body []byte) error {
	return c.PutType(rel, body, "application/json")
}

// PutType writes a resource's whole body with an explicit content type (the
// blob path uses application/octet-stream, as XClip does).
func (c *Client) PutType(rel string, body []byte, contentType string) error {
	resp, err := c.Do("PUT", rel, body, contentType)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("webdav: PUT %s: %s", rel, resp.Status)
	}
	return nil
}

// Delete removes a resource; a missing one is not an error.
func (c *Client) Delete(rel string) error {
	resp, err := c.Do("DELETE", rel, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("webdav: DELETE %s: %s", rel, resp.Status)
	}
	return nil
}

// DeviceHead is one device's section of head.json (XClip's WebDavDeviceHead;
// serde defaults make every field optional on the wire).
type DeviceHead struct {
	LatestOpSeq       int64 `json:"latest_op_seq"`
	SnapshotUpdatedAt int64 `json:"snapshot_updated_at"`
	SnapshotOpSeq     int64 `json:"snapshot_op_seq"`
	SettingsUpdatedAt int64 `json:"settings_updated_at"`
}

// SyncHead is head.json itself (XClip's WebDavSyncHead).
type SyncHead struct {
	UpdatedAt int64                  `json:"updated_at"`
	Devices   map[string]*DeviceHead `json:"devices"`
}

// ParseHead decodes head.json; corrupt or empty data reports false (the
// caller rebuilds from an empty head, as XClip does).
func ParseHead(data []byte) (*SyncHead, bool) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return &SyncHead{Devices: map[string]*DeviceHead{}}, true
	}
	var head SyncHead
	if err := json.Unmarshal([]byte(trimmed), &head); err != nil {
		return nil, false
	}
	if head.Devices == nil {
		head.Devices = map[string]*DeviceHead{}
	}
	return &head, true
}

// Marshal serialises head.json (every field, as serde does).
func (h *SyncHead) Marshal() ([]byte, error) {
	if h.Devices == nil {
		h.Devices = map[string]*DeviceHead{}
	}
	return json.Marshal(h)
}

// Merge folds an incoming head into the base, taking the maximum of every
// field per device (XClip's merge_webdav_sync_heads).
func (h *SyncHead) Merge(in *SyncHead) {
	if in == nil {
		return
	}
	if in.UpdatedAt > h.UpdatedAt {
		h.UpdatedAt = in.UpdatedAt
	}
	if h.Devices == nil {
		h.Devices = map[string]*DeviceHead{}
	}
	for id, d := range in.Devices {
		if d == nil {
			continue
		}
		cur, ok := h.Devices[id]
		if !ok {
			cp := *d
			h.Devices[id] = &cp
			continue
		}
		cur.LatestOpSeq = max64(cur.LatestOpSeq, d.LatestOpSeq)
		cur.SnapshotUpdatedAt = max64(cur.SnapshotUpdatedAt, d.SnapshotUpdatedAt)
		cur.SnapshotOpSeq = max64(cur.SnapshotOpSeq, d.SnapshotOpSeq)
		cur.SettingsUpdatedAt = max64(cur.SettingsUpdatedAt, d.SettingsUpdatedAt)
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// DevicePath is one device's snapshot file ("devices/<device>.json").
func DevicePath(device string) string { return DevicesPath + "/" + device + ".json" }

// SettingsPathFor is one device's settings snapshot file.
func SettingsPathFor(device string) string { return SettingsPath + "/" + device + ".json" }
