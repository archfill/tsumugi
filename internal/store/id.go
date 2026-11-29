package store

import (
	"crypto/rand"
	"sync"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	idMu   sync.Mutex
	idLast int64
	idRand [10]byte
)

// NewID returns a ULID: 26 characters of Crockford base32 that sort by creation time.
// IDs created within the same millisecond stay increasing.
func NewID() string {
	idMu.Lock()
	defer idMu.Unlock()
	ms := time.Now().UnixMilli()
	if ms > idLast {
		idLast = ms
		if _, err := rand.Read(idRand[:]); err != nil {
			panic("store: random source failed: " + err.Error())
		}
	} else {
		ms = idLast
		for i := len(idRand) - 1; i >= 0; i-- {
			idRand[i]++
			if idRand[i] != 0 {
				break
			}
		}
	}
	var b [16]byte
	b[0], b[1], b[2] = byte(ms>>40), byte(ms>>32), byte(ms>>24)
	b[3], b[4], b[5] = byte(ms>>16), byte(ms>>8), byte(ms)
	copy(b[6:], idRand[:])
	return encode(b)
}

// encode writes 128 bits as 26 base32 characters (2 leading zero bits).
func encode(b [16]byte) string {
	out := make([]byte, 26)
	var acc uint
	var bits uint
	pos := 25
	for i := 15; i >= 0; i-- {
		acc |= uint(b[i]) << bits
		bits += 8
		for bits >= 5 && pos >= 0 {
			out[pos] = crockford[acc&31]
			acc >>= 5
			bits -= 5
			pos--
		}
	}
	if pos >= 0 {
		out[pos] = crockford[acc&31]
	}
	return string(out)
}
