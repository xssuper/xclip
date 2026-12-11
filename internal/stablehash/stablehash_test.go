package stablehash

import (
	"strings"
	"testing"
)

// TestFrozenVector pins the SipHash-1-3 output against the value frozen in
// tiez-clipboard's stable_hash_vector.txt (b"tiez".as_slice().hash()).
func TestFrozenVector(t *testing.T) {
	if got := Bytes([]byte("tiez")); got != 5379393474178521090 {
		t.Fatalf("Bytes([]byte(\"xclip\")) = %d, want 5379393474178521090", got)
	}
}

// TestTextFrozenVector pins Text against the Rust str-Hash form: UTF-8 bytes
// followed by a 0xff terminator (std's Hash derive for str). Values from the
// oracle transcription of stable_hash.rs, cross-checked against the frozen
// Bytes vector's convention.
func TestTextFrozenVector(t *testing.T) {
	cases := []struct {
		in   string
		want uint64
	}{
		{"tiez", 18029447091006724360},
		{`C:\attachments\img.png`, 3397487174234446153},
		{"", 3476900567878811119},
	}
	for _, c := range cases {
		if got := Text(c.in); got != c.want {
			t.Fatalf("Text(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

// TestLengths pins the slice-form outputs for the lengths the Rust test
// walks, so a future edit that changes the algorithm cannot slip through.
func TestLengths(t *testing.T) {
	want := map[int]uint64{
		0: 13646096770106105413, 1: 15877719499815107262, 7: 17933785570845671838,
		8: 13671601552969692294, 9: 11531315345986016903, 15: 8181720506598352928,
		16: 7232639557998555988, 17: 4904176230325915751, 63: 6462961301426418965,
		64: 18191407791901577328, 65: 265965527474317490, 1000: 14038148123302579167,
		10000: 13440560944930516180,
	}
	for n, w := range want {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(uint32(i) * 31 % 251)
		}
		if got := Bytes(data); got != w {
			t.Fatalf("Bytes(len %d) = %d, want %d", n, got, w)
		}
	}
}

// TestDeterminism covers the Rust test's own property: the same input always
// hashes the same, across calls.
func TestDeterminism(t *testing.T) {
	for _, n := range []int{0, 1, 7, 8, 9, 15, 16, 17, 63, 64, 65, 1000, 10000} {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(uint32(i) * 31 % 251)
		}
		if first, second := Bytes(data), Bytes(data); first != second {
			t.Fatalf("len %d: %d != %d across calls", n, first, second)
		}
	}
}

// TestDistinctInputsDiffer guards against a degenerate hash collapsing the
// inputs the clipboard pipeline dedups on.
func TestDistinctInputsDiffer(t *testing.T) {
	seen := map[uint64]string{}
	inputs := []string{"", "a", "ab", "abc", "abcde", "xclip", "XClip", "hello world", strings.Repeat("x", 64), strings.Repeat("x", 65)}
	for _, s := range inputs {
		h := Bytes([]byte(s))
		if prev, ok := seen[h]; ok {
			t.Fatalf("collision: %q and %q both hash to %d", prev, s, h)
		}
		seen[h] = s
	}
}

// TestBytesMatchesSliceForm pins the convention the frozen vector established:
// Bytes(s) is exactly Rust's &[u8]::hash — the little-endian length prefix
// followed by the bytes, hashed as one stream (NOT a second prefixing pass).
func TestBytesMatchesSliceForm(t *testing.T) {
	for _, s := range []string{"", "a", "xclip", `C:\attachments\img.png`, strings.Repeat("中", 100)} {
		data := []byte(s)
		var prefix [8]byte
		for i := 0; i < 8; i++ {
			prefix[i] = byte(uint64(len(data)) >> (8 * i))
		}
		stream := append(append([]byte{}, prefix[:]...), data...)
		// Bytes hashes writeUSize(len)+write(data); the same stream hashed
		// directly must give the same value.
		h := newHasher()
		h.write(stream)
		if got, want := Bytes(data), h.finish(); got != want {
			t.Fatalf("Bytes(%q) = %d, direct stream hash = %d", s, got, want)
		}
	}
}
