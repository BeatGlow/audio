// Package songlengths looks up SID tune lengths in an HVSC Songlengths.md5
// database.
//
// A database is a compact table that is searched in place. Tunes are sorted
// by the first 8 bytes of their MD5. The table holds the entry count, then
// per tune the uvarint delta of its prefix to the previous prefix, the
// subtune count and one uvarint per subtune: seconds<<1, or milliseconds<<1|1
// when the length has a fractional second. A sparse index of fixed size
// records (prefix, table offset) for every 1<<shift-th tune restarts the delta
// chain, so a lookup binary searches the index and decodes at most 1<<shift
// tunes.
package songlengths

import (
	"encoding/binary"
	"time"
)

//go:generate go run gen.go

// restartShift is log2 of the number of tunes between two index records.
const restartShift = 5

// indexRecord is the size of an index record: a big endian 64 bit prefix and
// a big endian 32 bit table offset.
const indexRecord = 12

// DB is a song length database. The zero value is empty.
type DB struct {
	table   string
	index   string
	shift   uint
	n       int
	skipped int
}

// newDB wraps an encoded table and its index.
func newDB(table, index string, shift uint) *DB {
	d := &DB{table: table, index: index, shift: shift}
	if table != "" {
		n, _ := uvarint(table, 0)
		d.n = int(n)
	}
	return d
}

// builtin is the database generated from the HVSC release in the repository.
var builtin = newDB(builtinTable, builtinIndex, builtinShift)

// Builtin returns the database generated from the bundled Songlengths.md5.
func Builtin() *DB { return builtin }

// Len returns the number of tunes in the database.
func (d *DB) Len() int { return d.n }

// Skipped returns the number of lines Parse could not use.
func (d *DB) Skipped() int { return d.skipped }

// Lookup returns the subtune lengths of the tune with the given MD5, as
// found in the database key. Only the first 8 bytes are compared.
func (d *DB) Lookup(md5 [16]byte) ([]time.Duration, bool) {
	return d.lookup(binary.BigEndian.Uint64(md5[:8]))
}

// LookupFile returns the subtune lengths of a SID file. It tries the MD5 of
// the whole file first and the legacy HVSC fingerprint second.
func (d *DB) LookupFile(sid []byte) ([]time.Duration, bool) {
	if l, ok := d.Lookup(MD5(sid)); ok {
		return l, true
	}
	if sum, ok := LegacyMD5(sid); ok {
		return d.Lookup(sum)
	}
	return nil, false
}

func (d *DB) lookup(key uint64) ([]time.Duration, bool) {
	if d.n == 0 {
		return nil, false
	}
	// Find the last index record with a prefix at or below the key.
	lo, hi := 0, len(d.index)/indexRecord
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if be64(d.index, m*indexRecord) <= key {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo == 0 {
		return nil, false
	}
	rec := (lo - 1) * indexRecord
	cur := be64(d.index, rec)
	pos := int(be32(d.index, rec+8))
	tune := (lo - 1) << d.shift
	end := min(tune+1<<d.shift, d.n)

	// The restart tune carries its full prefix in the index, so its delta
	// is skipped. Entries below the key are skipped without decoding their
	// lengths: the scan counts varint terminators.
	t := d.table
	pos = skipUvarint(t, pos)
	for first := true; tune < end; tune++ {
		if !first {
			var delta uint64
			var sh uint
			for {
				b := t[pos]
				pos++
				delta |= uint64(b&0x7f) << sh
				if b < 0x80 {
					break
				}
				sh += 7
			}
			cur += delta
		}
		first = false
		if cur > key {
			return nil, false
		}
		count, next := uvarint(t, pos)
		pos = next
		if cur == key {
			out := make([]time.Duration, count)
			for i := range out {
				var v uint64
				v, pos = uvarint(t, pos)
				out[i] = decodeLength(v)
			}
			return out, true
		}
		for n := count; n > 0; pos++ {
			if t[pos] < 0x80 {
				n--
			}
		}
	}
	return nil, false
}

// decodeLength turns a stored subtune value into a duration.
func decodeLength(v uint64) time.Duration {
	if v&1 == 0 {
		return time.Duration(v>>1) * time.Second
	}
	return time.Duration(v>>1) * time.Millisecond
}

// uvarint reads a uvarint at s[i] and returns it with the next position.
func uvarint(s string, i int) (uint64, int) {
	b := s[i]
	if b < 0x80 {
		return uint64(b), i + 1
	}
	v := uint64(b & 0x7f)
	for shift := uint(7); ; shift += 7 {
		i++
		b = s[i]
		v |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return v, i + 1
		}
	}
}

// skipUvarint returns the position after the uvarint at s[i].
func skipUvarint(s string, i int) int {
	for s[i] >= 0x80 {
		i++
	}
	return i + 1
}

func be64(s string, i int) uint64 {
	_ = s[i+7]
	return uint64(s[i])<<56 | uint64(s[i+1])<<48 | uint64(s[i+2])<<40 | uint64(s[i+3])<<32 |
		uint64(s[i+4])<<24 | uint64(s[i+5])<<16 | uint64(s[i+6])<<8 | uint64(s[i+7])
}

func be32(s string, i int) uint32 {
	_ = s[i+3]
	return uint32(s[i])<<24 | uint32(s[i+1])<<16 | uint32(s[i+2])<<8 | uint32(s[i+3])
}
