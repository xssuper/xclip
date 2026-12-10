// Package stablehash is the hash whose output never changes between Rust
// releases: SipHash-1-3 with zero keys, which is what Rust's DefaultHasher
// computes today, frozen here so existing content hashes and attachment file
// names (img_<hash>.png) keep matching across app updates.
//
// Ported line-by-line from tiez-clipboard's src-tauri/src/infrastructure/
// stable_hash.rs. Rust hashes a &[u8] as write_usize(len) followed by the
// bytes (the length prefix goes through write as little-endian bytes, as
// std's SipHasher13 does on little-endian targets); Bytes reproduces exactly
// that. Text hashes a string the way Rust's str Hash derive does: the UTF-8
// bytes followed by a 0xff terminator.
package stablehash

import (
	"encoding/binary"
	"math/bits"
)

// The zero-key SipHash-1-3 state, from stable_hash.rs Default.
const (
	k0 uint64 = 0x736f6d6570736575
	k1 uint64 = 0x646f72616e646f6d
	k2 uint64 = 0x6c7967656e657261
	k3 uint64 = 0x7465646279746573
)

type hasher struct {
	v0, v1, v2, v3 uint64
	tail           uint64
	ntail          int
	length         uint64
}

func newHasher() *hasher {
	return &hasher{v0: k0, v1: k1, v2: k2, v3: k3}
}

func (h *hasher) round() {
	h.v0 += h.v1
	h.v1 = bits.RotateLeft64(h.v1, 13)
	h.v1 ^= h.v0
	h.v0 = bits.RotateLeft64(h.v0, 32)
	h.v2 += h.v3
	h.v3 = bits.RotateLeft64(h.v3, 16)
	h.v3 ^= h.v2
	h.v0 += h.v3
	h.v3 = bits.RotateLeft64(h.v3, 21)
	h.v3 ^= h.v0
	h.v2 += h.v1
	h.v1 = bits.RotateLeft64(h.v1, 17)
	h.v1 ^= h.v2
	h.v2 = bits.RotateLeft64(h.v2, 32)
}

func (h *hasher) compress(m uint64) {
	h.v3 ^= m
	h.round() // c = 1
	h.v0 ^= m
}

// write mirrors StableHasher::write: fill the tail, compress full 8-byte
// chunks little-endian, keep the remainder in tail.
func (h *hasher) write(data []byte) {
	h.length += uint64(len(data))
	rest := data
	if h.ntail != 0 {
		for h.ntail < 8 {
			if len(rest) == 0 {
				return
			}
			h.tail |= uint64(rest[0]) << (8 * h.ntail)
			h.ntail++
			rest = rest[1:]
		}
		h.compress(h.tail)
		h.tail = 0
		h.ntail = 0
	}
	n := len(rest) / 8
	for i := 0; i < n; i++ {
		h.compress(binary.LittleEndian.Uint64(rest[i*8 : (i+1)*8]))
	}
	rem := rest[n*8:]
	for i, b := range rem {
		h.tail |= uint64(b) << (8 * i)
	}
	h.ntail = len(rem)
}

// writeUSize mirrors StableHasher::write_usize: the value as 8 little-endian
// bytes through write, as std's SipHasher13 does on little-endian targets.
func (h *hasher) writeUSize(v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	h.write(b[:])
}

// finish mirrors StableHasher::finish: the length's low byte and the tail
// packed into one compress, v2 ^= 0xff, then d = 3 rounds.
func (h *hasher) finish() uint64 {
	b := ((h.length & 0xff) << 56) | h.tail
	h.compress(b)
	h.v2 ^= 0xff
	for i := 0; i < 3; i++ { // d = 3
		h.round()
	}
	return h.v0 ^ h.v1 ^ h.v2 ^ h.v3
}

// Bytes hashes raw bytes the way Rust hashes a &[u8]: the little-endian
// length prefix followed by the bytes. The frozen vector (stable_hash.rs's
// own test, b"tiez".as_slice().hash()) is 5379393474178521090.
func Bytes(data []byte) uint64 {
	h := newHasher()
	h.writeUSize(uint64(len(data)))
	h.write(data)
	return h.finish()
}

// Text hashes a string the way Rust's str Hash derive does: the UTF-8 bytes
// followed by a 0xff terminator (no length prefix).
func Text(s string) uint64 {
	h := newHasher()
	h.write([]byte(s))
	h.write([]byte{0xff})
	return h.finish()
}
