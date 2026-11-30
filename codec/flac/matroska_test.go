package flac_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
	_ "github.com/BeatGlow/audio/codec/matroska"
)

func TestMatroskaFLACPreservesChannelLabelsAndShortTail(t *testing.T) {
	const frames = 4099
	format := audio.Format{
		RateHz:   44100,
		Layout:   audio.Layout{"guide", audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
	}
	want := flacTestPCM(len(format.Layout), frames, format.Encoding.Bits)
	var file bytes.Buffer
	encoder, err := audio.NewEncoder[int32](t.Context(), &file, flac.Matroska{}, format)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := encoder.WriteFrames(want); err != nil || n != frames {
		t.Fatalf("wrote %d of %d frames: %v", n, frames, err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(file.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if got := decoder.PCMFormat(); !got.Equal(format) {
		t.Fatalf("decoded format = %+v, want %+v", got, format)
	}
	got := make(audio.Buffer[int32], len(want))
	for ch := range got {
		got[ch] = make([]int32, frames+1)
	}
	n, err := decoder.ReadFrames(got)
	if n != frames || !errors.Is(err, io.EOF) {
		t.Fatalf("decoded %d frames, error %v, want %d frames and EOF", n, err, frames)
	}
	for ch, plane := range got {
		if !slices.Equal(plane[:n], want[ch]) {
			t.Errorf("lossless samples differ in channel %q", format.Layout[ch])
		}
	}
}
