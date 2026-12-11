package mqttsvc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

func readRandom(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic("mqtt: system random source")
	}
}

// noticeNamespace prefixes the sync-notification topics (XClip's
// sync_notifications.rs NOTICE_NAMESPACE).
const noticeNamespace = "xclip-sync/"

const (
	maxNoticeBytes = 1024
	recentLimit    = 256
	noticeVersion  = 1
	noticeKind     = "webdav_changed"
)

// NotificationTopic is the WebDAV-changed topic of an MQTT topic (XClip's
// notification_topic): the topic trimmed of whitespace and trailing slashes,
// hashed, under the notice namespace.
func NotificationTopic(mqttTopic string) string {
	root := strings.TrimRight(strings.TrimSpace(mqttTopic), "/")
	sum := sha256.Sum256([]byte(root))
	return fmt.Sprintf("%sv1/%s/changed", noticeNamespace, hex.EncodeToString(sum[:]))
}

// WebDAVScope is the sync location's digest (XClip's webdav_scope): the URL
// without fragment or credentials, the username and the base path, joined by
// newlines and hashed. An unparseable or non-http URL has no scope.
func WebDAVScope(rawURL, username, basePath string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	// Parse with net/url so the scope is canonical the way TieZ's reqwest::Url
	// makes it: the scheme and host lower-case, the default port (80/443)
	// dropped, credentials and fragment removed, and a trailing slash irrelevant.
	// The hand-rolled split was case-sensitive (HTTPS://… scored no scope), kept
	// the host's case and port, and only stripped credentials when a path
	// followed — so the same endpoint written differently on two devices hashed
	// to different scopes and the notices never matched.
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname()) // lower-cased, port stripped
	if (scheme == "http" && parsed.Port() == "80") ||
		(scheme == "https" && parsed.Port() == "443") {
		// Default port: omit it so https://host:443/dav == https://host/dav.
	} else if parsed.Port() != "" {
		host = host + ":" + parsed.Port()
	}
	path := strings.TrimRight(parsed.EscapedPath(), "/")
	normalized := scheme + "://" + host + path
	target := normalized + "\n" + strings.TrimSpace(username) + "\n" +
		strings.Trim(strings.TrimSpace(basePath), "/")
	sum := sha256.Sum256([]byte(target))
	return hex.EncodeToString(sum[:]), true
}

// Route says what a published topic carries.
type Route int

const (
	RouteClipboard Route = iota
	RouteSyncNotice
	RouteIgnore
)

// RoutePublish classifies an incoming topic (XClip's route_publish): the own
// notice topic is a notice; any other xclip-sync/ topic is a future or
// malformed notice (never clipboard text); everything else is clipboard.
func RoutePublish(topic, ownNoticeTopic string) Route {
	if topic == ownNoticeTopic {
		return RouteSyncNotice
	}
	if strings.HasPrefix(topic, noticeNamespace) {
		return RouteIgnore
	}
	return RouteClipboard
}

// Notice is the webdav_changed payload.
type Notice struct {
	V        int    `json:"v"`
	Kind     string `json:"kind"`
	Scope    string `json:"scope"`
	DeviceID string `json:"device_id"`
	EventID  string `json:"event_id"`
}

// EncodeNotice builds the payload (a fresh random event id).
func EncodeNotice(scope, deviceID string) ([]byte, error) {
	return json.Marshal(Notice{
		V: noticeVersion, Kind: noticeKind,
		Scope: scope, DeviceID: deviceID, EventID: newEventID(),
	})
}

// NoticeReceiver accepts notices with XClip's filters: not retained, within
// the size ceiling, version and kind exact, the scope matching, another
// device's id (1-128 bytes), a UUID event id, and not seen before (256 FIFO).
type NoticeReceiver struct {
	mu     sync.Mutex
	recent []string
}

// Accept reports whether the notice should trigger a sync.
func (r *NoticeReceiver) Accept(payload []byte, retained bool, scope, ownDevice string) bool {
	if retained || len(payload) > maxNoticeBytes {
		return false
	}
	var notice Notice
	if err := json.Unmarshal(payload, &notice); err != nil {
		return false
	}
	if notice.V != noticeVersion || notice.Kind != noticeKind || notice.Scope != scope {
		return false
	}
	if notice.DeviceID == "" || len(notice.DeviceID) > 128 || notice.DeviceID == ownDevice {
		return false
	}
	if !isUUID(notice.EventID) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, seen := range r.recent {
		if seen == notice.EventID {
			return false
		}
	}
	if len(r.recent) >= recentLimit {
		r.recent = r.recent[1:]
	}
	r.recent = append(r.recent, notice.EventID)
	return true
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range []byte(s) {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isHex(byte(c)) {
				return false
			}
		}
	}
	return true
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func newEventID() string {
	var b [16]byte
	readRandom(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant
	const hexDigits = "0123456789abcdef"
	var out strings.Builder
	for i, v := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out.WriteByte('-')
		}
		out.WriteByte(hexDigits[v>>4])
		out.WriteByte(hexDigits[v&0xf])
	}
	return out.String()
}

// Handler routes the broker's messages: notices wake the sync, clipboard
// text feeds the ingest hook. It owns the E2E key handling and the replay
// protection; the replay window itself lives in e2e.OpenMqttText (the FIFO and
// freshness live there, not here — the field this comment used to describe was
// dead).
type Handler struct {
	mu         sync.Mutex
	notice     NoticeReceiver
	ingest     func(text string)
	noticeSink func() // called when an accepted notice arrives
	// persistDigest stores the applied retained digest (the app writes it to
	// the settings table, so a restart does not re-apply it).
	persistDigest func(string)
	ownDevice     string
	ownTopic      string
	scope         string
	e2e           interface {
		OpenMqttText(payload string, nowMS int64) (string, Rejector)
	}
	nowFunc      func() int64
	lastRetained string // sha256 of the last applied retained payload
}

// SetOwnTopic installs the MQTT topic the notices are compared against.
func (h *Handler) SetOwnTopic(topic string) {
	h.mu.Lock()
	h.ownTopic = topic
	h.mu.Unlock()
}

// Rejector mirrors e2e.Reject without importing the package (uiapp wires
// it); the values match e2e's rejection kinds one for one.
type Rejector int

const (
	RejectNone Rejector = iota
	RejectNotEncrypted
	RejectUndecryptable
	RejectStale
	RejectReplayed
)

// HandlerConfig wires the Handler.
type HandlerConfig struct {
	OwnDevice  string
	OwnTopic   string
	Ingest     func(text string)
	NoticeSink func()
	// PersistDigest stores the applied retained digest (nil: memory only).
	PersistDigest func(string)
	// OpenMqtt opens an E2E mqtt payload; nil means no key (plaintext only).
	OpenMqtt func(payload string, nowMS int64) (string, Rejector)
	NowFunc  func() int64
}

// NewHandler builds the router.
func NewHandler(cfg HandlerConfig) *Handler {
	if cfg.NowFunc == nil {
		cfg.NowFunc = func() int64 { return time.Now().UnixMilli() }
	}
	h := &Handler{
		ownDevice:     cfg.OwnDevice,
		ownTopic:      cfg.OwnTopic,
		ingest:        cfg.Ingest,
		noticeSink:    cfg.NoticeSink,
		persistDigest: cfg.PersistDigest,
		nowFunc:       cfg.NowFunc,
	}
	if cfg.OpenMqtt != nil {
		h.e2e = openMqttAdapter{cfg.OpenMqtt}
	}
	return h
}

type openMqttAdapter struct {
	fn func(string, int64) (string, Rejector)
}

func (a openMqttAdapter) OpenMqttText(payload string, nowMS int64) (string, Rejector) {
	return a.fn(payload, nowMS)
}

// SetRetainedDigest remembers (or reads) the last applied retained payload
// digest, so a stale retained message cannot re-apply after a restart
// (XClip's mqtt_last_retained_sha256).
func (h *Handler) SetRetainedDigest(digest string) {
	h.mu.Lock()
	h.lastRetained = digest
	h.mu.Unlock()
}

// RetainedDigest is the current digest ("" when none was applied).
func (h *Handler) RetainedDigest() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastRetained
}

// Message is one broker delivery.
func (h *Handler) Message(topic string, payload []byte, retain bool) {
	h.mu.Lock()
	own := NotificationTopic(h.ownTopic)
	scope := h.scope
	h.mu.Unlock()
	switch RoutePublish(topic, own) {
	case RouteSyncNotice:
		if h.notice.Accept(payload, retain, scope, h.ownDevice) && h.noticeSink != nil {
			h.noticeSink()
		}
	case RouteClipboard:
		h.clipboard(payload, retain)
	}
}

// SetScope installs the WebDAV scope the notices must match.
func (h *Handler) SetScope(scope string) {
	h.mu.Lock()
	h.scope = scope
	h.mu.Unlock()
}

func (h *Handler) clipboard(payload []byte, retain bool) {
	text := string(payload)
	if h.e2e != nil {
		opened, rej := h.e2e.OpenMqttText(text, h.nowFunc())
		if rej != RejectNone {
			return // plaintext with a key, stale, replayed or undecryptable
		}
		text = opened
	} else if strings.HasPrefix(strings.TrimSpace(text), "tze1:") {
		return // sealed while keyless: ignored (XClip's compatibility rule)
	}
	// JSON messages carry the text in one of several fields; anything else
	// is the message itself.
	if final := extractMessageText(text); final != text {
		text = final
	}
	if retain {
		digest := sha256Hex(payload)
		h.mu.Lock()
		same := h.lastRetained == digest
		h.lastRetained = digest
		persist := h.persistDigest
		h.mu.Unlock()
		if same {
			return // the broker redelivers retained on every reconnect
		}
		if persist != nil {
			persist(digest)
		}
	}
	if h.ingest != nil {
		h.ingest(text)
	}
}

// extractMessageText pulls the content field out of a JSON message (XClip's
// field order: msg, content, body, text, message; numbers and booleans are
// stringified).
func extractMessageText(payload string) string {
	trimmed := strings.TrimSpace(payload)
	if !strings.HasPrefix(trimmed, "{") {
		return trimmed
	}
	var val map[string]any
	if err := json.Unmarshal([]byte(trimmed), &val); err != nil {
		return trimmed
	}
	for _, field := range []string{"msg", "content", "body", "text", "message"} {
		v, ok := val[field]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return formatNumber(t)
		case bool:
			if t {
				return "true"
			}
			return "false"
		}
	}
	return trimmed
}

func formatNumber(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%g", f)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
