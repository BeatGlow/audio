package audio_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio"
)

func TestReadSourceFormatFindsAACWithLeadingPadding(t *testing.T) {
	// The fixture is a fragmented MP4 containing 48 kHz AAC silence.
	plain, err := os.ReadFile("testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	padded := append([]byte("\x00\x00\x00\x08free"), plain...)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{
			name: "unmodified container",
			data: plain,
		},
		{
			name: "leading free box",
			data: padded,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := audio.SourceFormat{
				Codec:        "AAC",
				SampleRateHz: 48_000,
			}
			if got := audio.ReadSourceFormat(bytes.NewReader(tc.data)); got != want {
				t.Errorf("source format = %+v, want %+v", got, want)
			}
			if got := audio.ReadSourceFormat(bytes.NewBuffer(tc.data)); got != want {
				t.Errorf("buffer source format = %+v, want %+v", got, want)
			}
		})
	}
}

func TestReadSourceFormatRequiresBoundedAACDescriptorLengths(t *testing.T) {
	// AAC-LC at 48 kHz, stereo. DecoderConfigDescriptor starts after the
	// ES_ID and flags and is followed by SLConfigDescriptor.
	descriptor := []byte{
		0, 1, 0, 4, 17, 0x40, 0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		5, 2, 0x11, 0x90, 6, 1, 2,
	}
	for _, tc := range []struct {
		name string
		size []byte
		want audio.SourceFormat
	}{
		{
			name: "four-byte length",
			size: []byte{0x80, 0x80, 0x80, byte(len(descriptor))},
			want: audio.SourceFormat{
				Codec:        audio.CodecAAC,
				SampleRateHz: 48_000,
			},
		},
		{
			name: "five-byte length with zero padding",
			size: []byte{0x80, 0x80, 0x80, 0x80, byte(len(descriptor))},
			want: audio.SourceFormat{
				Codec:        audio.CodecAAC,
				SampleRateHz: 48_000,
			},
		},
		{
			name: "six-byte length encoding",
			size: []byte{0x80, 0x80, 0x80, 0x80, 0x80, byte(len(descriptor))},
		},
		{
			name: "declared size overflows 32 bits",
			size: []byte{0x90, 0x80, 0x80, 0x80, byte(len(descriptor))},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			esds := waveformMP4TestBox("esds", []byte{0, 0, 0, 0, 3}, tc.size, descriptor)
			entry := waveformMP4TestBox("mp4a", make([]byte, 28), esds)
			stsd := waveformMP4TestBox("stsd", []byte{0, 0, 0, 0, 0, 0, 0, 1}, entry)
			for _, name := range []string{"stbl", "minf", "mdia", "trak", "moov"} {
				stsd = waveformMP4TestBox(name, stsd)
			}
			if got := audio.ReadSourceFormat(bytes.NewReader(stsd)); got != tc.want {
				t.Fatalf("source format = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func waveformMP4TestBox(kind string, parts ...[]byte) []byte {
	size := 8
	for _, part := range parts {
		size += len(part)
	}
	box := make([]byte, 4, size)
	binary.BigEndian.PutUint32(box, uint32(size))
	box = append(box, kind...)
	for _, part := range parts {
		box = append(box, part...)
	}
	return box
}
