package psid

import (
	"bytes"
	"strings"
)

// cp1252High maps bytes $80-$9F to Unicode (Windows-1252). The five bytes
// that Windows-1252 leaves undefined map to the same code point.
var cp1252High = [32]rune{
	0x20ac, 0x0081, 0x201a, 0x0192, 0x201e, 0x2026, 0x2020, 0x2021,
	0x02c6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008d, 0x017d, 0x008f,
	0x0090, 0x2018, 0x2019, 0x201c, 0x201d, 0x2022, 0x2013, 0x2014,
	0x02dc, 0x2122, 0x0161, 0x203a, 0x0153, 0x009d, 0x017e, 0x0178,
}

// headerStrings decodes the name, author and released fields from data. When
// all three are ASCII, the three strings share one allocation.
func headerStrings(data []byte) (name, author, released string) {
	offsets := [3]int{offName, offAuthor, offReleased}
	var fields [3][]byte
	for i, off := range offsets {
		fields[i] = trimNUL(data[off : off+stringLen])
	}
	if !isASCII(fields[0]) || !isASCII(fields[1]) || !isASCII(fields[2]) {
		return decodeText(data[offName : offName+stringLen]),
			decodeText(data[offAuthor : offAuthor+stringLen]),
			decodeText(data[offReleased : offReleased+stringLen])
	}
	var buf [3 * stringLen]byte
	p := 0
	for _, f := range fields {
		p += copy(buf[p:], f)
	}
	all := string(buf[:p])
	a := len(fields[0])
	b := a + len(fields[1])
	return all[:a], all[a:b], all[b:]
}

// trimNUL returns b up to the first NUL byte.
func trimNUL(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// isASCII reports whether every byte of b is below $80.
func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// decodeText trims b at the first NUL and decodes it. Bytes above $7F are
// read as Windows-1252, the encoding the format specifies for all versions.
func decodeText(b []byte) string {
	b = trimNUL(b)
	if isASCII(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c >= 0x80 && c < 0xa0 {
			sb.WriteRune(cp1252High[c-0x80])
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}
