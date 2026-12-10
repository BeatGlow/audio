package golden_test

import (
	"bytes"
	"encoding/binary"
)

// signal builds deterministic full scale signed 32-bit planes with integer
// arithmetic only. Each channel mixes a triangle wave of its own period with
// quiet noise, and starts with a few full scale samples.
func signal(channels, frames int) [][]int32 {
	planes := make([][]int32, channels)
	state := uint32(0x5d024ba2)
	for ch := range planes {
		planes[ch] = make([]int32, frames)
	}
	for i := range frames {
		for ch := range planes {
			period := int64(97 + 46*ch)
			phase := int64(i) % period
			// A triangle wave between -2^29 and 2^29.
			wave := phase << 31 / period
			if wave > 1<<30 {
				wave = 1<<31 - wave
			}
			wave -= 1 << 29
			state = state*1664525 + 1013904223
			planes[ch][i] = int32(wave + int64(int32(state)>>8))
		}
	}
	for i, v := range []int32{1<<31 - 1, -1 << 31, 0, -1, 1} {
		if i < frames {
			for ch := range planes {
				planes[ch][i] = v
			}
		}
	}
	return planes
}

// id3Tag builds an ID3v2.4 tag from UTF-8 text frames.
func id3Tag(frames ...[2]string) []byte {
	var body bytes.Buffer
	for _, frame := range frames {
		body.WriteString(frame[0])
		body.Write(syncsafe(len(frame[1]) + 1))
		body.Write([]byte{0, 0, 3})
		body.WriteString(frame[1])
	}
	out := []byte{'I', 'D', '3', 4, 0, 0}
	out = append(out, syncsafe(body.Len())...)
	return append(out, body.Bytes()...)
}

func syncsafe(n int) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(n&0x7f|n<<1&0x7f00|n<<2&0x7f0000|n<<3&0x7f000000))
}

var leadingID3 = id3Tag([2]string{"TIT2", "Golden leading title"}, [2]string{"TPE1", "Golden leading artist"})

// sampleMetadata covers every normalized key, a custom field, multiple values
// and artwork.
func sampleMetadata() metadata {
	field := func(name, key, scope string, values ...string) tagField {
		return tagField{namespace: "vorbis", name: name, key: key, scope: scope, values: values}
	}
	return metadata{
		tags: []tagField{
			field("TITLE", "title", "track", "Golden title"),
			field("ARTIST", "artists", "track", "First artist", "Second artist"),
			field("ALBUM", "album", "album", "Golden album"),
			field("ALBUMARTIST", "album-artists", "album", "Album artist"),
			field("GENRE", "genres", "track", "Ambient", "Electronic"),
			field("DATE", "date", "track", "2026-01-02"),
			field("TRACKNUMBER", "track-number", "track", "3"),
			field("TRACKTOTAL", "track-count", "album", "12"),
			field("DISCNUMBER", "disc-number", "album", "1"),
			field("DISCTOTAL", "disc-count", "album", "2"),
			field("GOLDEN_CUSTOM", "unknown", "file", "custom Zoë"),
		},
		artwork: []artwork{{
			mime: "image/png", role: "front", description: "cover",
			content: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde"),
		}},
	}
}

// titleMetadata is the smallest metadata set, for formats that reject others.
func titleMetadata() metadata {
	m := sampleMetadata()
	return metadata{tags: m.tags[:1]}
}
