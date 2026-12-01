package waveform_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp3/header"
	"github.com/BeatGlow/audio/waveform"
)

func TestMP3WaveformRecoversAfterLeadingID3(t *testing.T) {
	data := readMediaFixture(t, "mp3-gapless-mono-44100.mp3")
	const tagBytes = 45 // ID3v2.4 header plus 35 bytes of title and padding.
	invalidTag := bytes.Clone(data[:tagBytes])
	invalidTag[3] = 0xff
	largeTag := make([]byte, 133496)
	copy(largeTag, data[:tagBytes])
	for i, size := 9, len(largeTag)-10; i >= 6; i, size = i-1, size>>7 {
		largeTag[i] = byte(size & 0x7f)
	}
	want, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		tag       []byte
		audio     []byte
		junkBytes int
		recover   bool
	}{
		{"tagged recording with junk", data[:tagBytes], data[tagBytes:], 1035, true},
		{"recording with a large tag followed by junk", largeTag, data[tagBytes:], 1035, true},
		{"tagged recording beyond search limit", data[:tagBytes], data[tagBytes:], 32 << 10, false},
		{"untagged recording with junk", nil, data[tagBytes:], 1035, false},
		{"invalid ID3 header followed by junk", invalidTag, data[tagBytes:], 1035, false},
		{"tagged junk with a lone sync header", data[:tagBytes], nil, 1035, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			junk := bytes.Repeat([]byte{0xa5}, tc.junkBytes)
			copy(junk[3:], data[tagBytes:tagBytes+4])
			input := bytes.Join([][]byte{tc.tag, junk, tc.audio}, nil)
			formatCodec, formatRate := audio.ReadSourceFormat(bytes.NewReader(input))
			got, err := waveform.WaveForm(t.Context(), bytes.NewReader(input), int64(len(input)), waveform.Options{})
			if !tc.recover {
				if formatCodec != "" || formatRate != 0 || !errors.Is(err, audio.ErrUnsupportedFormat) {
					t.Fatalf("unrecognized prefix gave format %q at %d Hz and waveform error %v", formatCodec, formatRate, err)
				}
				return
			}
			if formatCodec != header.Identifier || formatRate != 44_100 {
				t.Errorf("source format = %q at %d Hz, want MP3 at 44100 Hz", formatCodec, formatRate)
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				t.Error("waveform changed after adding junk between the tag and audio")
			}
			streamFormatCodec, streamFormatRate := audio.ReadSourceFormat(bytes.NewBuffer(input))
			wantStreamCodec, wantStreamRate := formatCodec, formatRate
			if len(tc.tag) > 64<<10 {
				wantStreamCodec, wantStreamRate = "", 0
			}
			if streamFormatCodec != wantStreamCodec || streamFormatRate != wantStreamRate {
				t.Errorf("nonseekable source format = %q at %d Hz, want %q at %d Hz", streamFormatCodec, streamFormatRate, wantStreamCodec, wantStreamRate)
			}
			decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewBuffer(input))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = decoder.Close() }()
			if title := decoder.Metadata().Title(); title != "Waveform test" {
				t.Errorf("stream title = %q", title)
			}
			block, err := decoder.NextBlock()
			if err != nil || block.Frames() == 0 {
				t.Errorf("stream returned %d frames and error %v", block.Frames(), err)
			}
			metadata, err := audio.ReadMetadata(t.Context(), bytes.NewReader(input), int64(len(input)))
			if err != nil || metadata.Title() != "Waveform test" {
				t.Errorf("title = %q, error = %v", metadata.Title(), err)
			}
		})
	}
}
