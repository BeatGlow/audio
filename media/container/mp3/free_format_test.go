package mp3_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestFreeFormatMP3PlaysWithAlternatingFramePadding(t *testing.T) {
	const size = 418
	const frameCount = 5
	var stream []byte
	for i := range frameCount {
		padding := i % 2
		frame := make([]byte, size+padding)
		copy(frame, "\xff\xfb\x00\xc0") // MPEG-1 at 44.1 kHz, mono, free format.
		frame[2] |= byte(padding << 1)
		stream = append(stream, frame...)
	}

	for _, makeReader := range []struct {
		name string
		open func() io.Reader
	}{
		{"seekable", func() io.Reader { return bytes.NewReader(stream) }},
		{"forward only", func() io.Reader { return bytes.NewBuffer(stream) }},
	} {
		t.Run(makeReader.name, func(t *testing.T) {
			gotCodec, gotRate := probeSource(t, makeReader.open())
			if gotCodec != "mp3" || gotRate != 44_100 {
				t.Fatalf("source format = %q at %d Hz, want 44.1 kHz MP3", gotCodec, gotRate)
			}
			decoder, err := media.NewReader[float32](t.Context(), makeReader.open())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := decoder.Close(); err != nil {
					t.Error(err)
				}
			})
			var samples int
			for {
				block, err := decoder.NextBlock()
				samples += block.Frames()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if want := frameCount * 1152; samples != want {
				t.Fatalf("decoded %d samples, want %d", samples, want)
			}
		})
	}

	peaks, err := waveform.File(t.Context(), bytes.NewReader(stream), int64(len(stream)), waveform.Options{})
	if err != nil || len(peaks) != 2048 {
		t.Fatalf("waveform produced %d points: %v", len(peaks), err)
	}
}

func TestMP3ReportsCorruptionAfterTheValidAudioPrefix(t *testing.T) {
	const frameSize = 417
	const prefixFrames = 3
	for _, tc := range []struct {
		name    string
		corrupt func([]byte)
	}{
		{"lost sync", func(frame []byte) { frame[0] = 0x55 }},
		{"main data exceeds the frame", func(frame []byte) {
			// First granule's 12-bit part2_3_length. The reservoir
			// offset is zero so these bits cannot fit.
			frame[6] |= 0x3f
			frame[7] |= 0xfc
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := untagged(7)
			tc.corrupt(input[prefixFrames*frameSize:])
			if formatCodec, formatRate := probeSource(t, bytes.NewReader(input)); formatCodec != "mp3" {
				t.Fatalf("source format = %q at %d Hz, want MP3", formatCodec, formatRate)
			}
			decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(input))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := decoder.Close(); err != nil {
					t.Error(err)
				}
			})
			var samples int
			for range prefixFrames {
				block, err := decoder.NextBlock()
				if err != nil {
					t.Fatal(err)
				}
				samples += block.Frames()
			}
			if want := prefixFrames * 1152; samples != want {
				t.Fatalf("decoded %d samples, want %d", samples, want)
			}
			for range 2 {
				block, err := decoder.NextBlock()
				if block.Frames() != 0 || !errors.Is(err, mp3.ErrCorruptStream) {
					t.Fatalf("after corruption got %d samples, error %v", block.Frames(), err)
				}
			}
			peaks, err := waveform.File(t.Context(), bytes.NewReader(input), int64(len(input)), waveform.Options{})
			if len(peaks) != 0 || !errors.Is(err, mp3.ErrCorruptStream) {
				t.Fatalf("waveform returned %d points and %v, want corruption", len(peaks), err)
			}
		})
	}
}

func TestMP3ReportsTruncationBeforeItsDeclaredGaplessEnd(t *testing.T) {
	const frames = 3*1152 + 200
	const frameBytes = 384 // MPEG-1 at 48 kHz, 128 kb/s.
	format := audio.Format{
		RateHz: 48000, Layout: audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	var encoded bytes.Buffer
	buffer := audio.Buffer[float32]{make([]float32, frames)}
	if err := newEncode(t, &encoded, 128, format, buffer, withFrames(frames)); err != nil {
		t.Fatal(err)
	}
	input := encoded.Bytes()[:encoded.Len()-frameBytes]
	decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := decoder.Close(); err != nil {
			t.Error(err)
		}
	})
	n, err := decoder.ReadFrames(buffer)
	if n != 4*1152-1057 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("got %d frames and %v before the missing final frame", n, err)
	}
}

func TestMP3ReadsVBRIFrameCountWithoutPlayingTheMetadataFrame(t *testing.T) {
	const frameSize = 417
	const audioFrames = 3
	input := untagged(1 + audioFrames)
	vbri := input[36:frameSize]
	copy(vbri, "VBRI")
	binary.BigEndian.PutUint16(vbri[4:], 1)
	binary.BigEndian.PutUint32(vbri[10:], uint32(len(input)))
	binary.BigEndian.PutUint32(vbri[14:], audioFrames)

	decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := decoder.Close(); err != nil {
			t.Error(err)
		}
	})
	counter, ok := decoder.(audio.FrameCounter)
	if !ok {
		t.Fatal("VBRI frame count is unavailable")
	}
	const samples = audioFrames * 1152
	if n, known := counter.FrameCount(); !known || n != samples {
		t.Fatalf("frame count = %d, known = %v, want %d", n, known, samples)
	}
	buffer := audio.Buffer[float32]{make([]float32, samples+1)}
	if n, err := decoder.ReadFrames(buffer); n != samples || !errors.Is(err, io.EOF) {
		t.Fatalf("decoded %d samples and %v, want %d and EOF", n, err, samples)
	}
}

// probeSource returns the codec and sample rate of the first stream.
func probeSource(t testing.TB, r io.Reader) (media.CodecID, int) {
	t.Helper()
	info, err := media.Probe(t.Context(), r)
	if err != nil || len(info.Streams) == 0 {
		t.Fatalf("probe: %v", err)
	}
	return info.Streams[0].Codec, info.Streams[0].Format.RateHz
}
