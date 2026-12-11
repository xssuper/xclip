// Package e2e is XClip's end-to-end encryption for MQTT messages and WebDAV
// sync files. The format is specified in docs/E2E-ENCRYPTION.md and shared
// byte for byte with the mobile app (xclip-mobile/src/lib/e2e.ts) and the
// Rust original (src-tauri/src/services/e2e.rs); keep all three in step.
package e2e

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

const (
	magicByte  = "TZE1"
	mqttPrefix = "tze1:"
	nonceLen   = 12
	tagLen     = 16
	// MQTT messages further than this from our clock are treated as replays.
	mqttMaxSkewMS = int64(10 * 60 * 1000)
	// seenLimit is the replay-protection id cache (FIFO, oldest evicted).
	seenLimit = 512
)

// Kind is the sealed box's purpose. The AAD binds a box to its kind, so a
// snapshot box never opens as an ops box.
type Kind int

const (
	KindMqtt Kind = iota
	KindSnapshot
	KindOps
	KindSettings
	KindBlob
)

// legacySalt is the AAD/derivation salt before the project rename: boxes sealed
// under it (the "tiez" era) still open, so an existing cloud sync needs no
// migration. New boxes seal under the current salt.
const legacySalt = "tiez-e2e-v1"

// AAD is the associated-data string of the kind (XClip's Kind::aad).
func (k Kind) AAD() string {
	switch k {
	case KindMqtt:
		return "xclip-e2e-v1/mqtt"
	case KindSnapshot:
		return "xclip-e2e-v1/snapshot"
	case KindOps:
		return "xclip-e2e-v1/ops"
	case KindSettings:
		return "xclip-e2e-v1/settings"
	case KindBlob:
		return "xclip-e2e-v1/blob"
	}
	return ""
}

// aad returns the kind's AAD under a salt.
func aad(kind Kind, salt string) string {
	switch kind {
	case KindMqtt:
		return salt + "/mqtt"
	case KindSnapshot:
		return salt + "/snapshot"
	case KindOps:
		return salt + "/ops"
	case KindSettings:
		return salt + "/settings"
	case KindBlob:
		return salt + "/blob"
	}
	return ""
}

// Keys are the purpose keys derived from the shared 32-byte master key, so
// one key never serves two jobs.
type Keys struct {
	master      [32]byte
	mqttKey     []byte
	webdavKey   []byte
	blobNameKey []byte
	fingerprint string

	mu   sync.Mutex
	seen []string
}

// aadFor returns the kind's AAD under the current salt; aADLegacy the pre-rename
// salt, so Open can retry boxes sealed before the rename.
func (k *Keys) aadFor(kind Kind) string    { return aad(kind, "xclip-e2e-v1") }
func (k *Keys) aADLegacy(kind Kind) string { return aad(kind, legacySalt) }

// FromMaster derives the purpose keys and the fingerprint
// (SHA-256(master)'s first 4 bytes, uppercase hex, as XXXX-XXXX).
func FromMaster(master [32]byte) *Keys {
	digest := sha256.Sum256(master[:])
	upper := fmt.Sprintf("%02X%02X%02X%02X", digest[0], digest[1], digest[2], digest[3])
	return &Keys{
		master:      master,
		mqttKey:     hmacSHA256(master[:], []byte("xclip-e2e-v1 mqtt")),
		webdavKey:   hmacSHA256(master[:], []byte("xclip-e2e-v1 webdav")),
		blobNameKey: hmacSHA256(master[:], []byte("xclip-e2e-v1 blob-name")),
		fingerprint: upper[:4] + "-" + upper[4:],
	}
}

// Parse reads a key as written by Generate (base64url, no padding); standard
// base64 and padding are accepted too. Only a 32-byte payload is a key.
func Parse(text string) (*Keys, bool) {
	cleaned := strings.TrimSpace(text)
	cleaned = strings.TrimRight(cleaned, "=")
	cleaned = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r':
			return -1
		}
		return r
	}, cleaned)
	cleaned = strings.ReplaceAll(cleaned, "+", "-")
	cleaned = strings.ReplaceAll(cleaned, "/", "_")
	raw, err := base64.RawURLEncoding.DecodeString(cleaned)
	if err != nil || len(raw) != 32 {
		return nil, false
	}
	var master [32]byte
	copy(master[:], raw)
	return FromMaster(master), true
}

// Generate is a new random key, base64url without padding.
func Generate() string {
	var master [32]byte
	if _, err := rand.Read(master[:]); err != nil {
		panic("e2e: system random source")
	}
	return base64.RawURLEncoding.EncodeToString(master[:])
}

// Fingerprint is shown so users can compare devices.
func (k *Keys) Fingerprint() string { return k.fingerprint }

func (k *Keys) keyFor(kind Kind) []byte {
	if kind == KindMqtt {
		return k.mqttKey
	}
	return k.webdavKey
}

// Seal boxes plaintext with a fresh random nonce.
func (k *Keys) Seal(kind Kind, plain []byte) []byte {
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		panic("e2e: system random source")
	}
	return k.SealWithNonce(kind, plain, nonce)
}

// SealWithNonce boxes plaintext with a caller-chosen nonce (test vectors).
func (k *Keys) SealWithNonce(kind Kind, plain, nonce []byte) []byte {
	gcm := newGCM(k.keyFor(kind))
	sealed := gcm.Seal(nil, nonce, plain, []byte(kind.AAD()))
	out := make([]byte, 0, len(magicByte)+nonceLen+len(sealed))
	out = append(out, magicByte...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out
}

// Open unboxes data. false for anything that isn't a valid box for this key
// and kind (plaintext, another key, tampered, truncated).
func (k *Keys) Open(kind Kind, sealed []byte) ([]byte, bool) {
	if !IsSealed(sealed) || len(sealed) < len(magicByte)+nonceLen+tagLen {
		return nil, false
	}
	rest := sealed[len(magicByte):]
	nonce := rest[:nonceLen]
	body := rest[nonceLen:]
	gcm := newGCM(k.keyFor(kind))
	plain, err := gcm.Open(nil, nonce, body, []byte(k.aadFor(kind)))
	if err != nil {
		// A box sealed before the salt rename: retry under the legacy AAD.
		plain, err = gcm.Open(nil, nonce, body, []byte(k.aADLegacy(kind)))
		if err != nil {
			return nil, false
		}
	}
	return plain, true
}

// BlobName is the blob file name for content: keyed, so names don't reveal
// content hashes (lowercase hex, as the Rust original).
func (k *Keys) BlobName(plain []byte) string {
	return hex.EncodeToString(hmacSHA256(k.blobNameKey, plain))
}

// SealMqttText seals an MQTT payload: "tze1:" + standard base64 (with
// padding) of the box.
func (k *Keys) SealMqttText(json string) string {
	return mqttPrefix + base64.StdEncoding.EncodeToString(k.Seal(KindMqtt, []byte(json)))
}

// Reject says why an MQTT payload was not accepted.
type Reject int

const (
	RejectNone Reject = iota
	// RejectNotEncrypted: plaintext while a key is set.
	RejectNotEncrypted
	// RejectUndecryptable: sealed with another key, or damaged.
	RejectUndecryptable
	RejectStale
	RejectReplayed
)

// OpenMqttText decrypts an MQTT payload and checks it is fresh and not seen
// before. Returns the inner JSON text.
func (k *Keys) OpenMqttText(payload string, nowMS int64) (string, Reject) {
	trimmed := strings.TrimSpace(payload)
	encoded, ok := strings.CutPrefix(trimmed, mqttPrefix)
	if !ok {
		return "", RejectNotEncrypted
	}
	sealed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", RejectUndecryptable
	}
	plain, ok := k.Open(KindMqtt, sealed)
	if !ok {
		return "", RejectUndecryptable
	}
	text := string(plain)
	var val struct {
		Timestamp int64  `json:"timestamp"`
		ID        string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &val); err != nil {
		return "", RejectUndecryptable
	}
	skew := nowMS - val.Timestamp
	if skew < 0 {
		skew = -skew
	}
	if skew > mqttMaxSkewMS {
		return "", RejectStale
	}
	if val.ID == "" || !k.rememberID(val.ID) {
		return "", RejectReplayed
	}
	return text, RejectNone
}

// rememberID is the replay-protection cache: a FIFO of seen ids, oldest
// evicted past the cap.
func (k *Keys) rememberID(id string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, known := range k.seen {
		if known == id {
			return false
		}
	}
	if len(k.seen) >= seenLimit {
		k.seen = k.seen[1:]
	}
	k.seen = append(k.seen, id)
	return true
}

// IsSealed reports whether data is a TZE1 box.
func IsSealed(data []byte) bool { return bytes.HasPrefix(data, []byte(magicByte)) }

// IsSealedMqttText reports whether an MQTT payload is a tze1: box.
func IsSealedMqttText(payload string) bool {
	return strings.HasPrefix(strings.TrimSpace(payload), mqttPrefix)
}

func newGCM(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic("e2e: AES-256 with a 32-byte key does not fail")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		panic("e2e: AES-GCM does not fail")
	}
	return gcm
}

func hmacSHA256(key, msg []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(msg)
	return h.Sum(nil)
}
