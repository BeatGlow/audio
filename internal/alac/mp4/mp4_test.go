package mp4_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/BeatGlow/audio/internal/alac/mp4"
)

func TestFindALACTrackValidatesPacketExtentsAgainstMedia(t *testing.T) {
	box := func(kind string, parts ...[]byte) []byte {
		var data [8]byte
		copy(data[4:], kind)
		body := bytes.Join(parts, nil)
		binary.BigEndian.PutUint32(data[:], uint32(len(data)+len(body)))
		return append(data[:], body...)
	}
	words := func(values ...uint32) []byte {
		var data []byte
		for _, value := range values {
			data = binary.BigEndian.AppendUint32(data, value)
		}
		return data
	}
	for _, tc := range []struct {
		name             string
		offsetAdjustment int
		invalid          bool
	}{
		{name: "64-bit offset into media"},
		{name: "offset into non-media box", offsetAdjustment: 12, invalid: true},
		{name: "packet crosses media boundary", offsetAdjustment: 1, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cookie := bytes.Repeat([]byte{42}, 24)
			config := box("alac", words(0), cookie)
			description := box("stsd", words(0, 1), box("alac", make([]byte, 28), config))
			sizes := box("stsz", words(0, 4, 1))
			runs := box("stsc", words(0, 1, 1, 1, 1))
			movieAt := func(at int) []byte {
				offsets := box("co64", words(0, 1, 0, uint32(at)))
				table := box("stbl", description, sizes, offsets, runs)
				return box("moov", box("trak", box("mdia", box("minf", table))))
			}
			mediaAt := len(movieAt(0)) + 8
			media := box("mdat", []byte{1, 2, 3, 4})
			data := bytes.Join([][]byte{movieAt(mediaAt + tc.offsetAdjustment), media, box("free", make([]byte, 8))}, nil)

			gotCookie, samples, err := mp4.FindALACTrack(t.Context(), bytes.NewReader(data))
			if tc.invalid {
				if err == nil || len(samples) != 0 {
					t.Fatalf("reader exposed a packet outside its media payload: %v, %v", samples, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(gotCookie, config) || len(samples) != 1 {
				t.Fatalf("unexpected ALAC track: %x, %v", gotCookie, samples)
			}
			sample := samples[0]
			if sample.Offset != uint64(mediaAt) || sample.Size != 4 {
				t.Fatalf("packet has wrong extent: %+v", sample)
			}
		})
	}
}
