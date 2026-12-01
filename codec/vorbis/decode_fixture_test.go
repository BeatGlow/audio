package vorbis_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/codec/vorbis/header"
	"github.com/BeatGlow/audio/waveform"
)

func TestVorbisDecodesWithCorrectTimingAndSpeakerOrder(t *testing.T) {
	surround := audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	for _, tc := range []struct {
		file      string
		reference string
		title     string
		layout    audio.Layout
		stream    bool
	}{
		{file: "vorbis-stereo.ogg", reference: "vorbis-stereo.s16le", title: "Vorbis tones", layout: audio.StereoLayout},
		{file: "vorbis-stereo.webm", reference: "vorbis-stereo.s16le", title: "Vorbis tones", layout: audio.StereoLayout},
		{file: "vorbis-51.ogg", reference: "vorbis-51.s16le", title: "Vorbis 5.1 tones", layout: surround, stream: true},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data := readVorbisFixture(t, tc.file)
			reference := readVorbisFixture(t, tc.reference)
			ctx := t.Context()
			input := bytes.NewReader(data)
			var probe io.Reader = input
			var decode io.Reader = input
			if tc.stream {
				probe, decode = bytes.NewBuffer(data), bytes.NewBuffer(data)
			}
			wantSourceCodec, wantSourceRate := header.Identifier, 48000
			if gotCodec, gotRate := audio.ReadSourceFormat(probe); gotCodec != wantSourceCodec || gotRate != wantSourceRate {
				t.Fatalf("source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantSourceCodec, wantSourceRate)
			}
			tags, err := audio.ReadMetadata(ctx, input, input.Size())
			if err != nil || tags.Title() != tc.title {
				t.Fatalf("file metadata title = %q, error %v", tags.Title(), err)
			}
			decoder, err := audio.NewDecoder[int16](ctx, decode)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			format := decoder.PCMFormat()
			if format.RateHz != 48000 || !slices.Equal(format.Layout, tc.layout) ||
				format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
				t.Fatalf("PCM format = %+v, want 48 kHz signed 16-bit with %v", format, tc.layout)
			}
			if got := decoder.Metadata().Title(); got != tc.title {
				t.Fatalf("decoder title = %q, want %q", got, tc.title)
			}
			checkVorbisPCM(t, decoder, len(tc.layout), reference)
			peaks, err := waveform.WaveForm(ctx, input, input.Size(), waveform.Options{Points: 16})
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != 16 || peaks[0][0] <= 0 || peaks[0][1] <= 0 {
				t.Fatalf("waveform did not contain 16 stereo peaks with audible PCM: %v", peaks)
			}
		})
	}
}

func TestOggVorbisReportsTruncatedPageDuringPlayback(t *testing.T) {
	data := readVorbisFixture(t, "vorbis-stereo.ogg")
	decoder, err := audio.NewDecoder[int16](t.Context(), bytes.NewBuffer(data[:len(data)-1]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	frames := 0
	for {
		block, err := decoder.NextBlock()
		if err != nil {
			if !errors.Is(err, io.ErrUnexpectedEOF) || frames == 0 {
				t.Fatalf("read %d frames, ended with %v, want audio followed by unexpected EOF", frames, err)
			}
			return
		}
		frames += block.Frames()
	}
}

func checkVorbisPCM(t *testing.T, decoder audio.Decoder[int16], channels int, reference []byte) {
	t.Helper()
	pos := 0
	for {
		block, err := decoder.NextBlock()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := range block.Frames() {
			for ch := range channels {
				if pos == len(reference) {
					t.Fatalf("extra PCM starting at frame %d", pos/(2*channels))
				}
				want := int(int16(binary.LittleEndian.Uint16(reference[pos:])))
				got := int(block[ch][i])
				// Independent decoders can round to adjacent int16 values.
				if delta := got - want; delta < -2 || delta > 2 {
					t.Fatalf("frame %d channel %d = %d, reference %d", pos/(2*channels), ch, got, want)
				}
				pos += 2
			}
		}
	}
	if pos != len(reference) {
		t.Fatalf("decoded %d frames, reference has %d", pos/(2*channels), len(reference)/(2*channels))
	}
}

func readVorbisFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
