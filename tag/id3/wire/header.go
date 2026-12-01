// Package wire reads and writes ID3v2 tags independently of codec registration.
package wire

// ChunkName is the ID3 tag chunk identifier used by IFF audio containers.
const ChunkName = "ID3 "

// Signature identifies a leading ID3v2 tag.
const Signature = "ID3"

// HeaderSize is the length of an ID3v2 header.
const HeaderSize = 10

// TagSize reports the bytes occupied by an ID3v2 tag, including its header
// and any ID3v2.4 footer.
func TagSize(header []byte) (size int64, ok bool) {
	if len(header) < HeaderSize || string(header[:len(Signature)]) != Signature {
		return 0, false
	}
	for _, b := range header[6:HeaderSize] {
		if b&0x80 != 0 {
			return 0, false
		}
		size = size<<7 | int64(b)
	}
	size += HeaderSize
	if header[3] == 4 && header[5]&0x10 != 0 {
		size += HeaderSize
	}
	return size, true
}

// LeadingSize checks the ID3v2 header syntax before using the tag to
// locate the beginning of an audio stream.
func LeadingSize(header []byte) (size int64, ok bool) {
	size, ok = TagSize(header)
	if !ok {
		return 0, false
	}
	version := header[3]
	if version < 2 || version > 4 || header[4] == 0xff || header[5]&(0xff>>version) != 0 {
		return 0, false
	}
	return size, true
}
