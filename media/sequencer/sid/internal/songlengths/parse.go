package songlengths

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
)

// entry is one parsed database line. The lengths live in a shared slab.
type entry struct {
	hi, lo uint64 // the MD5 as two big endian halves
	seq    int    // line order, to keep the first of identical keys
	off, n int    // the subtune lengths as slab[off:off+n], in milliseconds
}

// parsed is the content of a Songlengths file before encoding.
type parsed struct {
	entries []entry
	slab    []uint32
	skipped int
}

// Parse reads a Songlengths.md5 file. It takes the current format and the
// old format of HVSC before release 68, which has seconds only and optional
// attributes such as (G) after each length. Comments, section headers and
// lines it cannot use are skipped and counted by [DB.Skipped]. When a key
// appears twice, the first line wins.
func Parse(r io.Reader) (*DB, error) {
	src, err := readAll(r)
	if err != nil {
		return nil, err
	}
	p := parseText(src)
	es, err := p.unique(false)
	if err != nil {
		return nil, err
	}
	table, index := encode(es, p.slab, restartShift)
	d := newDB(string(table), string(index), restartShift)
	d.skipped = p.skipped
	return d, nil
}

// readAll reads r to the end. A reader with a Len method, such as
// bytes.Reader, sizes the buffer up front.
func readAll(r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	if l, ok := r.(interface{ Len() int }); ok {
		buf.Grow(l.Len() + 512)
	}
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}

// parseText splits src into database entries.
func parseText(src []byte) *parsed {
	lines := bytes.Count(src, []byte{'\n'})/2 + 1
	p := &parsed{entries: make([]entry, 0, lines), slab: make([]uint32, 0, lines+lines/2)}
	for len(src) > 0 {
		var line []byte
		if i := bytes.IndexByte(src, '\n'); i >= 0 {
			line, src = src[:i], src[i+1:]
		} else {
			line, src = src, nil
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == ';' || line[0] == '[' {
			continue
		}
		if !p.parseLine(line) {
			p.skipped++
		}
	}
	return p
}

// parseLine parses "md5=len len ..." and reports whether it was usable.
func (p *parsed) parseLine(line []byte) bool {
	if len(line) < 34 || line[32] != '=' {
		return false
	}
	var key [16]byte
	for i := range key {
		h, l := hexDigits[line[2*i]], hexDigits[line[2*i+1]]
		if h == 0 || l == 0 {
			return false
		}
		key[i] = (h-1)<<4 | (l - 1)
	}
	start := len(p.slab)
	rest := line[33:]
	for len(rest) > 0 {
		for len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t') {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			break
		}
		end := 0
		for end < len(rest) && rest[end] != ' ' && rest[end] != '\t' {
			end++
		}
		ms, ok := parseLength(rest[:end])
		if !ok {
			p.slab = p.slab[:start]
			return false
		}
		p.slab = append(p.slab, ms)
		rest = rest[end:]
	}
	if len(p.slab) == start {
		return false
	}
	p.entries = append(p.entries, entry{
		hi:  binary.BigEndian.Uint64(key[:8]),
		lo:  binary.BigEndian.Uint64(key[8:]),
		seq: len(p.entries),
		off: start,
		n:   len(p.slab) - start,
	})
	return true
}

// parseLength parses mm:ss[.S[S[S]]][(attributes)] into milliseconds.
func parseLength(t []byte) (uint32, bool) {
	if i := bytes.IndexByte(t, '('); i >= 0 {
		if t[len(t)-1] != ')' {
			return 0, false
		}
		t = t[:i]
	}
	colon := bytes.IndexByte(t, ':')
	if colon <= 0 || colon > 4 {
		return 0, false
	}
	var mins, sec, ms uint32
	for _, c := range t[:colon] {
		if c < '0' || c > '9' {
			return 0, false
		}
		mins = mins*10 + uint32(c-'0')
	}
	t = t[colon+1:]
	if len(t) < 1 {
		return 0, false
	}
	i := 0
	for i < len(t) && t[i] != '.' {
		if t[i] < '0' || t[i] > '9' || i == 2 {
			return 0, false
		}
		sec = sec*10 + uint32(t[i]-'0')
		i++
	}
	if i == 0 {
		return 0, false
	}
	if i < len(t) {
		frac := t[i+1:]
		if len(frac) < 1 || len(frac) > 3 {
			return 0, false
		}
		scale := uint32(100)
		for _, c := range frac {
			if c < '0' || c > '9' {
				return 0, false
			}
			ms += uint32(c-'0') * scale
			scale /= 10
		}
	}
	return (mins*60+sec)*1000 + ms, true
}

// hexDigits maps an ASCII hex digit to its value plus one; other bytes are 0.
var hexDigits = func() (t [256]byte) {
	for i := range 10 {
		t['0'+i] = byte(i + 1)
	}
	for i := range 6 {
		t['a'+i] = byte(i + 11)
		t['A'+i] = byte(i + 11)
	}
	return t
}()

// unique sorts the entries by MD5 and drops repeated keys, keeping the first
// line. Distinct keys that share the 8 byte prefix cannot both be stored: the
// first stays, and strict reports the clash as an error instead.
func (p *parsed) unique(strict bool) ([]entry, error) {
	es := p.entries
	slices.SortFunc(es, func(a, b entry) int {
		if a.hi != b.hi {
			return cmp.Compare(a.hi, b.hi)
		}
		if a.lo != b.lo {
			return cmp.Compare(a.lo, b.lo)
		}
		return cmp.Compare(a.seq, b.seq)
	})
	out := es[:0]
	for _, e := range es {
		if n := len(out); n > 0 && out[n-1].hi == e.hi {
			if strict && out[n-1].lo != e.lo {
				return nil, fmt.Errorf("songlengths: MD5 prefix %016x is shared by two tunes", e.hi)
			}
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// encode builds the table and the restart index for sorted unique entries.
func encode(es []entry, slab []uint32, shift uint) (table, index []byte) {
	table = binary.AppendUvarint(make([]byte, 0, len(es)*11+10), uint64(len(es)))
	index = make([]byte, 0, (len(es)>>shift+1)*indexRecord)
	var prev uint64
	for i, e := range es {
		if i&(1<<shift-1) == 0 {
			index = binary.BigEndian.AppendUint64(index, e.hi)
			index = binary.BigEndian.AppendUint32(index, uint32(len(table)))
		}
		table = binary.AppendUvarint(table, e.hi-prev)
		prev = e.hi
		table = binary.AppendUvarint(table, uint64(e.n))
		for _, ms := range slab[e.off : e.off+e.n] {
			if ms%1000 == 0 {
				table = binary.AppendUvarint(table, uint64(ms/1000)<<1)
			} else {
				table = binary.AppendUvarint(table, uint64(ms)<<1|1)
			}
		}
	}
	return table, index
}
