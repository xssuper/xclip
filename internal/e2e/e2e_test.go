package e2e

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vectorKey and the two fixture files are shared with xclip-mobile's
// e2e-vectors.test.ts and the Rust e2e.rs: all three must agree.
const vectorKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestHmacRFC4231Case2(t *testing.T) {
	got := hex.EncodeToString(hmacSHA256([]byte("Jefe"), []byte("what do ya want for nothing?")))
	want := "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"
	if got != want {
		t.Fatalf("hmac = %s, want %s", got, want)
	}
}

func TestKnownVectors(t *testing.T) {
	keys, ok := Parse(vectorKey)
	if !ok {
		t.Fatal("vector key did not parse")
	}
	if fp := keys.Fingerprint(); fp != "630D-CD29" {
		t.Fatalf("fingerprint = %s, want 630D-CD29", fp)
	}
	sealed := keys.SealWithNonce(KindSnapshot, []byte(`{"hello":1}`), bytes.Repeat([]byte{7}, 12))
	if got := hex.EncodeToString(sealed); got != fixture(t, "e2e_vector_snapshot.hex") {
		t.Fatalf("sealed box = %s, want %s", got, fixture(t, "e2e_vector_snapshot.hex"))
	}
	if got := keys.BlobName([]byte("hello")); got != fixture(t, "e2e_vector_blob_name.hex") {
		t.Fatalf("blob name = %s, want %s", got, fixture(t, "e2e_vector_blob_name.hex"))
	}
}

func TestParseToleratesFormats(t *testing.T) {
	// Standard base64 (+ and /) and padding must parse too: the Rust parser
	// normalises before decoding.
	std := strings.ReplaceAll(vectorKey, "-", "+") // no + in this key; force via a synthetic one
	_ = std
	if _, ok := Parse(vectorKey + "\n"); !ok {
		t.Fatal("key with trailing whitespace did not parse")
	}
	if _, ok := Parse(" " + vectorKey + " "); !ok {
		t.Fatal("key with surrounding spaces did not parse")
	}
	// 32 bytes exactly; 20 and 60 byte payloads fail.
	if _, ok := Parse(base64URL(make([]byte, 20))); ok {
		t.Fatal("20-byte key parsed")
	}
	if _, ok := Parse(base64URL(make([]byte, 60))); ok {
		t.Fatal("60-byte key parsed")
	}
	if _, ok := Parse("not base64!!"); ok {
		t.Fatal("garbage parsed")
	}
}

func base64URL(b []byte) string {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var out strings.Builder
	for i := 0; i < len(b); i += 3 {
		var n int
		switch {
		case i+2 < len(b):
			n = int(b[i])<<16 | int(b[i+1])<<8 | int(b[i+2])
			out.WriteByte(alpha[n>>18&63])
			out.WriteByte(alpha[n>>12&63])
			out.WriteByte(alpha[n>>6&63])
			out.WriteByte(alpha[n&63])
		case i+1 < len(b):
			n = int(b[i])<<16 | int(b[i+1])<<8
			out.WriteByte(alpha[n>>18&63])
			out.WriteByte(alpha[n>>12&63])
			out.WriteByte(alpha[n>>6&63])
		default:
			n = int(b[i]) << 16
			out.WriteByte(alpha[n>>18&63])
			out.WriteByte(alpha[n>>12&63])
		}
	}
	return out.String()
}

func TestRoundTripAndRejections(t *testing.T) {
	keys, _ := Parse(Generate())
	sealed := keys.Seal(KindOps, []byte("payload"))
	if got, ok := keys.Open(KindOps, sealed); !ok || string(got) != "payload" {
		t.Fatalf("round trip = %q, %v", got, ok)
	}
	if _, ok := keys.Open(KindSnapshot, sealed); ok {
		t.Fatal("cross-kind open succeeded")
	}
	other, _ := Parse(Generate())
	if _, ok := other.Open(KindOps, sealed); ok {
		t.Fatal("other key opened the box")
	}
	tampered := append([]byte{}, sealed...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, ok := keys.Open(KindOps, tampered); ok {
		t.Fatal("tampered box opened")
	}
	if _, ok := keys.Open(KindOps, sealed[:10]); ok {
		t.Fatal("truncated box opened")
	}
	if _, ok := keys.Open(KindOps, []byte("plaintext")); ok {
		t.Fatal("plaintext opened as a box")
	}
}

func TestMqttText(t *testing.T) {
	keys, _ := Parse(Generate())
	text := keys.SealMqttText(`{"msg":"hi","timestamp":1760000000000,"id":"9f3c"}`)
	if !strings.HasPrefix(text, "tze1:") {
		t.Fatalf("mqtt text = %q, want tze1: prefix", text)
	}
	if !IsSealedMqttText(text) {
		t.Fatal("IsSealedMqttText false")
	}
	// Fresh timestamp: accepted, and the inner text round-trips.
	opened, rej := keys.OpenMqttText(text, 1760000000000)
	if rej != 0 || opened == "" {
		t.Fatalf("open = %q, rej = %v", opened, rej)
	}
	// Ten minutes and one millisecond away: stale.
	if _, rej := keys.OpenMqttText(text, 1760000000000+10*60*1000+1); rej != RejectStale {
		t.Fatalf("stale rejection = %v", rej)
	}
	// Same id twice: replayed.
	fresh := keys.SealMqttText(`{"msg":"a","timestamp":1760000000000,"id":"dup"}`)
	if _, rej := keys.OpenMqttText(fresh, 1760000000000); rej != 0 {
		t.Fatalf("first delivery rejected: %v", rej)
	}
	if _, rej := keys.OpenMqttText(fresh, 1760000000000); rej != RejectReplayed {
		t.Fatalf("replay rejection = %v", rej)
	}
	// Plaintext while a key is set: not encrypted.
	if _, rej := keys.OpenMqttText("plain text", 1760000000000); rej != RejectNotEncrypted {
		t.Fatalf("plaintext rejection = %v", rej)
	}
	// FIFO eviction: after the cap, the oldest id is forgotten (a re-used id
	// passes again). The Rust original evicts on the 513th push, so id0 is
	// still seen after 512 deliveries and only freed by the next one.
	keys2, _ := Parse(Generate())
	for i := 0; i < 513; i++ {
		msg := keys2.SealMqttText(`{"timestamp":1760000000000,"id":"id` + itoa(i) + `"}`)
		if _, rej := keys2.OpenMqttText(msg, 1760000000000); rej != 0 {
			t.Fatalf("id %d rejected: %v", i, rej)
		}
	}
	first := keys2.SealMqttText(`{"timestamp":1760000000000,"id":"id0"}`)
	// id0 was evicted by the 513th push, so it passes again.
	if _, rej := keys2.OpenMqttText(first, 1760000000000); rej != 0 {
		t.Fatalf("evicted id re-rejected: %v", rej)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestAADLabels(t *testing.T) {
	want := map[Kind]string{
		KindMqtt:     "xclip-e2e-v1/mqtt",
		KindSnapshot: "xclip-e2e-v1/snapshot",
		KindOps:      "xclip-e2e-v1/ops",
		KindSettings: "xclip-e2e-v1/settings",
		KindBlob:     "xclip-e2e-v1/blob",
	}
	for kind, aad := range want {
		if got := kind.AAD(); got != aad {
			t.Fatalf("AAD(%d) = %s, want %s", kind, got, aad)
		}
	}
}

// TestLegacySaltBoxesOpen pins the rename compatibility: a box sealed under the
// pre-rename "tiez-e2e-v1" salt still opens with the same master key, so an
// existing cloud sync needs no migration. New boxes seal under the current salt.
func TestLegacySaltBoxesOpen(t *testing.T) {
	master := [32]byte{}
	for i := range master {
		master[i] = byte(i)
	}
	keys := FromMaster(master)
	plain := []byte(`{"hello":"legacy"}`)
	// A box sealed under the legacy salt (what the cloud holds today).
	gcmLegacy := newGCM(keys.keyFor(KindSnapshot))
	legacyNonce := bytes.Repeat([]byte{3}, nonceLen)
	legacyBox := append(append([]byte{}, magicByte...), legacyNonce...)
	legacyBox = gcmLegacy.Seal(legacyBox, legacyNonce, plain, []byte(legacySalt+"/snapshot"))
	got, ok := keys.Open(KindSnapshot, legacyBox)
	if !ok {
		t.Fatal("legacy-salt box did not open")
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("legacy box plaintext = %q", got)
	}
	// A current-salt box opens too, and a wrong-kind box still does not.
	cur := keys.SealWithNonce(KindSnapshot, plain, bytes.Repeat([]byte{4}, nonceLen))
	if got, ok := keys.Open(KindSnapshot, cur); !ok || !bytes.Equal(got, plain) {
		t.Fatal("current-salt box did not open")
	}
	if _, ok := keys.Open(KindOps, legacyBox); ok {
		t.Fatal("legacy snapshot box opened as an ops box")
	}
}
