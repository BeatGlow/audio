package audio_test

import (
	"bytes"
	"os"
	"testing"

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
		{name: "unmodified container", data: plain},
		{name: "leading free box", data: padded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := audio.SourceFormat{Codec: "AAC", SampleRateHz: 48_000}
			if got := audio.ReadSourceFormat(bytes.NewReader(tc.data)); got != want {
				t.Errorf("source format = %+v, want %+v", got, want)
			}
			if got := audio.ReadSourceFormat(bytes.NewBuffer(tc.data)); got != want {
				t.Errorf("buffer source format = %+v, want %+v", got, want)
			}
		})
	}
}
