package flac_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
	_ "github.com/BeatGlow/audio/codec/matroska"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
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

func TestMatroskaFLACWithoutPacketsHonorsDeclaredSampleCount(t *testing.T) {
	fixture, err := os.ReadFile("../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	// CodecPrivate retains the FLAC marker and STREAMINFO from the fixture.
	// STREAMINFO is the only metadata block in these packetless files.
	const streamInfoEnd = 42
	private := bytes.Clone(fixture[:streamInfoEnd])
	private[4] |= 0x80
	const sampleCountMask = 1<<36 - 1
	formatWord := binary.BigEndian.Uint64(private[18:26])
	if formatWord&sampleCountMask == 0 {
		t.Fatal("fixture STREAMINFO must declare a positive sample count")
	}

	for _, test := range []struct {
		name      string
		clearSize bool
		wantErr   error
	}{
		{name: "declared samples are missing", wantErr: io.ErrUnexpectedEOF},
		{name: "empty stream without a declared sample count", clearSize: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			codecPrivate := bytes.Clone(private)
			if test.clearSize {
				binary.BigEndian.PutUint64(codecPrivate[18:26], formatWord&^sampleCountMask)
				clear(codecPrivate[26:])
			}
			var file bytes.Buffer
			writer, err := matroskastream.NewWriter(&file, matroskastream.Track{
				CodecID: "A_FLAC", CodecPrivate: codecPrivate,
				SampleRate: 16000, Channels: 1, BitDepth: 16,
			}, matroskastream.WriteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.Finish(); err != nil {
				t.Fatal(err)
			}

			decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(file.Bytes()))
			if decoder != nil {
				t.Cleanup(func() { _ = decoder.Close() })
			}
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("opening packetless FLAC: error = %v, want %v", err, test.wantErr)
			}
			if test.wantErr == nil {
				block, err := decoder.NextBlock()
				if block.Frames() != 0 || !errors.Is(err, io.EOF) {
					t.Fatalf("reading empty FLAC: got %d frames, error %v, want EOF", block.Frames(), err)
				}
			}
		})
	}
}
