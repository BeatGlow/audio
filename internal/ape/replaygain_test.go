package ape_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/tag"
)

// apeV2 builds an APEv2 tag with a header and a footer from text items.
func apeV2(items ...[2]string) []byte {
	var body []byte
	for _, it := range items {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(it[1])))
		body = binary.LittleEndian.AppendUint32(body, 0)
		body = append(body, it[0]...)
		body = append(body, 0)
		body = append(body, it[1]...)
	}
	part := func(flags uint32) []byte {
		b := []byte("APETAGEX")
		b = binary.LittleEndian.AppendUint32(b, 2000)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(body)+32))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(items)))
		b = binary.LittleEndian.AppendUint32(b, flags)
		return append(b, make([]byte, 8)...)
	}
	return append(append(part(0xa0000000), body...), part(0x80000000)...)
}

// ReplayGain 2.0 specification, "Metadata format", APEv2: the same keys and
// value formats as Vorbis comments, as ASCII values. Key case is free.
func TestReadTagsReplayGain(t *testing.T) {
	data := apeV2(
		[2]string{"REPLAYGAIN_TRACK_GAIN", "-6.48 dB"},
		[2]string{"ReplayGain_Track_Peak", "0.988525"},
		[2]string{"replaygain_album_gain", "-7.03 dB"},
		[2]string{"REPLAYGAIN_ALBUM_PEAK", "1.000000"},
	)
	result, err := ape.ReadTags(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Texts {
		if f.Namespace != "apev2" || f.Key == tag.Unknown {
			t.Errorf("field %+v lacks its key", f)
		}
	}
	got := tag.NewMetadata(result.Texts, nil).ReplayGain()
	want := tag.ReplayGain{
		Track: tag.Gain{DB: -6.48, Peak: 0.988525, HasDB: true, HasPeak: true},
		Album: tag.Gain{DB: -7.03, Peak: 1, HasDB: true, HasPeak: true},
	}
	if got != want {
		t.Errorf("ReplayGain = %+v, want %+v", got, want)
	}
}
