// Package xfer moves the text history between devices or between an installed
// and a portable copy: a password-protected XCLIPFR archive (AES-256-GCM with
// a pbkdf2-derived key, the header as authenticated additional data), byte
// for byte the shape of the original secure_transfer.rs. Settings, image
// bytes, files and local rich-text attachments do not travel — only the text
// records (text/code/url/rich_text) that are not external; everything else is
// counted as excluded.
package xfer

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/crypto/pbkdf2"

	"xclip/internal/clipops"
	"xclip/internal/store"
)

// The wire format, verbatim from secure_transfer.rs.
const (
	// Magic is the archive's first 8 bytes (version 1).
	Magic = "XCLIPFR\x01"
	// HeaderLen is magic(8) ‖ salt(16) ‖ nonce(12).
	HeaderLen = 36
	// MaxPlain bounds the unsealed JSON (64 MiB).
	MaxPlain = 64 * 1024 * 1024
	// MaxRows bounds the entry count (50_000).
	MaxRows = 50_000

	pbkdf2Iterations = 600_000
	gcmNonceSize     = 12
	saltSize         = 16
	keySize          = 32
)

// Report is one transfer's outcome.
type Report struct {
	Transferred int
	Excluded    int
	// Failed counts rows an import could not insert: the transfer is partial,
	// and the caller has to say so instead of reporting a clean success.
	Failed int
	// Import marks the report as an import's, so the UI words it as one.
	Import bool
}

// entry is the JSON projection of a clipboard entry, field-named as upstream
// ClipboardEntry's serde names so an archive reads on both sides.
type entry struct {
	ContentType   string   `json:"content_type"`
	Content       string   `json:"content"`
	HTMLContent   *string  `json:"html_content,omitempty"`
	SourceApp     string   `json:"source_app"`
	SourceAppPath *string  `json:"source_app_path,omitempty"`
	Timestamp     int64    `json:"timestamp"`
	CreatedAt     int64    `json:"created_at,omitempty"`
	LastUsedAt    int64    `json:"last_used_at,omitempty"`
	SortAt        int64    `json:"sort_at,omitempty"`
	Preview       string   `json:"preview"`
	IsPinned      bool     `json:"is_pinned"`
	Tags          []string `json:"tags,omitempty"`
	Note          string   `json:"note,omitempty"`
	UseCount      int32    `json:"use_count,omitempty"`
	IsExternal    bool     `json:"is_external,omitempty"`
	PinnedOrder   int64    `json:"pinned_order,omitempty"`
}

// Archive is the sealed payload.
type Archive struct {
	Entries  []entry `json:"entries"`
	Excluded int     `json:"excluded"`
}

// passwordKey derives the 32-byte key (pbkdf2-HMAC-SHA256, 600k iterations),
// the password bounded to 12–1024 UTF-8 bytes as upstream requires.
func passwordKey(password string, salt []byte) ([]byte, error) {
	// BYTES, as upstream's Rust does (password.len()): counting runes accepted a
	// 600-character Chinese password (1800 bytes) that Rust rejected, so an
	// archive written here would not open in the Rust implementation.
	n := len(password)
	if n < 12 || n > 1024 {
		return nil, fmt.Errorf("xfer: password must be 12–1024 bytes")
	}
	return pbkdf2.Key([]byte(password), salt, pbkdf2Iterations, keySize, sha256.New), nil
}

// Seal encrypts plain under password into a XCLIPFR archive.
func Seal(plain []byte, password string) ([]byte, error) {
	if len(plain) > MaxPlain {
		return nil, errors.New("xfer: archive exceeds 64 MiB")
	}
	header := make([]byte, HeaderLen)
	copy(header, Magic)
	if _, err := rand.Read(header[8 : 8+saltSize]); err != nil {
		return nil, err
	}
	nonce := header[8+saltSize : HeaderLen]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	key, err := passwordKey(password, header[8:8+saltSize])
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, gcmNonceSize)
	if err != nil {
		return nil, err
	}
	// AAD = the whole header; the body is the ciphertext ‖ tag.
	body := gcm.Seal(nil, nonce, plain, header)
	out := make([]byte, 0, HeaderLen+len(body))
	out = append(out, header...)
	out = append(out, body...)
	return out, nil
}

// Unseal decrypts a XCLIPFR archive under password.
func Unseal(data []byte, password string) ([]byte, error) {
	if len(data) < HeaderLen+16 || len(data) > MaxPlain+HeaderLen+16 {
		return nil, errors.New("xfer: invalid archive size")
	}
	if string(data[:8]) != Magic {
		return nil, errors.New("xfer: unsupported archive format or version")
	}
	salt := data[8 : 8+saltSize]
	nonce := data[8+saltSize : HeaderLen]
	key, err := passwordKey(password, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, gcmNonceSize)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, data[HeaderLen:], data[:HeaderLen])
	if err != nil {
		return nil, errors.New("xfer: wrong password or damaged archive")
	}
	return plain, nil
}

// supported reports whether an entry travels in a transfer (text-family, not
// external — upstream's `supported`).
func supported(e store.Entry) bool {
	if e.IsExternal {
		return false
	}
	switch e.ContentType {
	case "text", "code", "url", "rich_text":
		return true
	}
	return false
}

// Export snapshots the library's text history into a XCLIPFR file at path.
func Export(s *store.Store, path, password string) (Report, error) {
	var rep Report
	all, _, err := s.List(store.ListFilter{Limit: 1 << 20})
	if err != nil {
		return rep, err
	}
	arch := Archive{Entries: make([]entry, 0, len(all))}
	for _, e := range all {
		if !supported(e) {
			rep.Excluded++
			continue
		}
		if len(arch.Entries) >= MaxRows {
			rep.Excluded++
			continue
		}
		arch.Entries = append(arch.Entries, entryOf(e))
		rep.Transferred++
	}
	// The archive carries its own excluded count; it was written as 0.
	arch.Excluded = rep.Excluded
	plain, err := json.Marshal(arch)
	if err != nil {
		return rep, err
	}
	sealed, err := Seal(plain, password)
	if err != nil {
		return rep, err
	}
	if err := os.WriteFile(path, sealed, 0o644); err != nil {
		return rep, err
	}
	return rep, nil
}

// ImportXfer reads a XCLIPFR file at path and inserts its entries into the
// library, deduping by content. acknowledgePlaintext is the portable-copy
// consent (XClip's secure_transfer_ack): an import stores plaintext, so the
// caller has to confirm it first — without the acknowledgement the import is
// refused.
func ImportXfer(s *store.Store, path, password string, acknowledgePlaintext bool) (Report, error) {
	rep := Report{Import: true}
	if !acknowledgePlaintext {
		return rep, errors.New("xfer: plaintext storage not acknowledged")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return rep, err
	}
	plain, err := Unseal(data, password)
	if err != nil {
		return rep, err
	}
	var arch Archive
	if err := json.Unmarshal(plain, &arch); err != nil {
		return rep, err
	}
	var firstErr error
	for _, e := range arch.Entries {
		html := e.HTMLContent
		ne := store.Entry{
			ContentType:   e.ContentType,
			Content:       clipops.NormalizeLineEndings(e.Content),
			HTMLContent:   html,
			SourceApp:     e.SourceApp,
			SourceAppPath: e.SourceAppPath,
			Timestamp:     e.Timestamp,
			CreatedAt:     e.CreatedAt,
			LastUsedAt:    e.LastUsedAt,
			SortAt:        e.SortAt,
			Preview:       e.Preview,
			IsPinned:      e.IsPinned,
			Tags:          e.Tags,
			Note:          e.Note,
			UseCount:      e.UseCount,
			IsExternal:    e.IsExternal,
			PinnedOrder:   e.PinnedOrder,
		}
		if ne.CreatedAt == 0 {
			ne.CreatedAt = ne.Timestamp
		}
		if ne.SortAt == 0 {
			ne.SortAt = ne.Timestamp
		}
		if clipops.IsTextType(ne.ContentType) {
			// The pipeline stamps the hash on every row it writes; a row
			// without one is invisible to the hash-based dedup, so the same
			// text copied again came in a second time.
			ne.ContentHash = store.CalcTextHash(ne.Content)
		}
		// Dedup by the pipeline's rule; a lookup that fails is an error, not a
		// licence to insert a duplicate.
		dup, err := clipops.DuplicateInLibrary(s, ne.Content, ne.ContentType, ne.HTMLContent)
		if err != nil {
			rep.Failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if dup {
			rep.Excluded++
			continue
		}
		if _, err := s.Insert(&ne); err != nil {
			rep.Failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		rep.Transferred++
	}
	if rep.Failed > 0 {
		return rep, fmt.Errorf("xfer: %d entries failed to import: %w", rep.Failed, firstErr)
	}
	return rep, nil
}

func entryOf(e store.Entry) entry {
	tags := e.Tags
	if tags == nil {
		tags = []string{}
	}
	return entry{
		ContentType:   e.ContentType,
		Content:       e.Content,
		HTMLContent:   e.HTMLContent,
		SourceApp:     e.SourceApp,
		SourceAppPath: e.SourceAppPath,
		Timestamp:     e.Timestamp,
		CreatedAt:     e.CreatedAt,
		LastUsedAt:    e.LastUsedAt,
		SortAt:        e.SortAt,
		Preview:       e.Preview,
		IsPinned:      e.IsPinned,
		Tags:          tags,
		Note:          e.Note,
		UseCount:      e.UseCount,
		IsExternal:    e.IsExternal,
		PinnedOrder:   e.PinnedOrder,
	}
}

// compile-time guards: the wire constants and the binary import are used.
var (
	_ = binary.LittleEndian
	_ = io.Discard
	_ = strings.TrimSpace
)
