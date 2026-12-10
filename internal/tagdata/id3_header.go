package tagdata

// ID3ChunkName is the ID3 tag chunk identifier used by IFF audio containers.
const ID3ChunkName = "ID3 "

// ID3Signature identifies a leading ID3v2 tag.
const ID3Signature = "ID3"

// ID3HeaderSize is the length of an ID3v2 header.
const ID3HeaderSize = 10

// ID3TagSize reports the bytes occupied by an ID3v2 tag, including its header
// and any ID3v2.4 footer.
func ID3TagSize(header []byte) (size int64, ok bool) {
	if len(header) < ID3HeaderSize || string(header[:len(ID3Signature)]) != ID3Signature {
		return 0, false
	}
	for _, b := range header[6:ID3HeaderSize] {
		if b&0x80 != 0 {
			return 0, false
		}
		size = size<<7 | int64(b)
	}
	size += ID3HeaderSize
	if header[3] == 4 && header[5]&0x10 != 0 {
		size += ID3HeaderSize
	}
	return size, true
}

// ID3LeadingSize checks the ID3v2 header syntax before using the tag to
// locate the beginning of an audio stream.
func ID3LeadingSize(header []byte) (size int64, ok bool) {
	size, ok = ID3TagSize(header)
	if !ok {
		return 0, false
	}
	version := header[3]
	if version < 2 || version > 4 || header[4] == 0xff || header[5]&(0xff>>version) != 0 {
		return 0, false
	}
	return size, true
}
