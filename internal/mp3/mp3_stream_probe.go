package mp3

import "io"

// ID3Signature identifies a leading ID3v2 tag.
const ID3Signature = "ID3"

// ID3HeaderSize is the length of an ID3v2 header.
const ID3HeaderSize = 10

// ID3v2Size reports the bytes occupied by an ID3v2 tag, including its header
// and any ID3v2.4 footer.
func ID3v2Size(header []byte) (size int64, ok bool) {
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

// Probe checks two consecutive Layer III headers starting at offset. It reports
// their common sample rate or zero when they do not identify an MP3 stream.
func Probe(source io.ReaderAt, size, offset int64) (sampleRate int, err error) {
	if size < HeaderSize || offset < 0 || offset > size-HeaderSize {
		return 0, nil
	}
	var header [HeaderSize]byte
	if _, err := source.ReadAt(header[:], offset); err != nil {
		return 0, err
	}
	frameSize, rate := FrameFormat(header[:])
	if frameSize < HeaderSize || int64(frameSize) > size-offset-HeaderSize {
		return 0, nil
	}
	if _, err := source.ReadAt(header[:], offset+int64(frameSize)); err != nil {
		return 0, err
	}
	if _, nextRate := FrameFormat(header[:]); nextRate != rate {
		return 0, nil
	}
	return rate, nil
}
