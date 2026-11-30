package aac_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac"
	_ "github.com/BeatGlow/audio/codec/matroska"
)

func TestAACLCEncoderPreservesStereoAndPresentation(t *testing.T) {
	const (
		rate     = 48000
		frames   = 4099
		priming  = 1024
		rawCount = 6144
	)
	want := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
	for ch, plane := range want {
		for i := range plane {
			phase := 2 * math.Pi * float64(i*(440+317*ch)) / rate
			plane[i] = float32((0.3 + 0.1*float64(ch)) * math.Sin(phase))
		}
	}
	// Reversed input planes must still decode in normal speaker order.
	pcm := audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.FrontRight, audio.FrontLeft},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}

	for _, test := range []struct {
		name      string
		spec      audio.EncoderSpec
		skip      int
		frames    int
		frameInfo bool
	}{
		{name: "forward-only ADTS", spec: aac.ADTS{}, skip: priming, frames: rawCount},
		{name: "MP4 with sample trim", spec: aac.MP4{}, frames: frames, frameInfo: true},
		{name: "forward-only Matroska with sample trim", spec: aac.Matroska{}, frames: frames},
	} {
		t.Run(test.name, func(t *testing.T) {
			var dst bytes.Buffer
			var out io.Writer = &dst
			var file *os.File
			if test.frameInfo {
				var err error
				file, err = os.Create(filepath.Join(t.TempDir(), "output.m4a"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = file.Close() })
				out = file
			}
			encoder, err := audio.NewEncoder[float32](t.Context(), out, test.spec, pcm,
				audio.WithEncodeFrameCount(frames))
			if err != nil {
				t.Fatal(err)
			}
			for start := 0; start < frames; {
				end := min(start+317, frames)
				count, err := encoder.WriteFrames(audio.Buffer[float32]{
					want[1][start:end], want[0][start:end],
				})
				if err != nil || count != end-start {
					t.Fatalf("wrote %d of %d frames: %v", count, end-start, err)
				}
				start = end
			}
			if err := encoder.Close(); err != nil {
				t.Fatal(err)
			}
			var in io.Reader = bytes.NewReader(dst.Bytes())
			if file != nil {
				if _, err := file.Seek(0, io.SeekStart); err != nil {
					t.Fatal(err)
				}
				in = file
			}
			decoder, err := audio.NewDecoder[float32](t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if format := decoder.PCMFormat(); format.RateHz != rate || len(format.Layout) != 2 ||
				format.Layout[0] != audio.FrontLeft || format.Layout[1] != audio.FrontRight {
				t.Fatalf("decoded format %+v", format)
			}
			if counter, ok := decoder.(audio.FrameCounter); test.frameInfo {
				if !ok {
					t.Fatal("MP4 lost its presentation frame count")
				}
				if got, known := counter.FrameCount(); !known || got != frames {
					t.Fatalf("MP4 presents %d frames, known %t, want %d", got, known, frames)
				}
			}
			var got [2][]float32
			for {
				block, err := decoder.NextBlock()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				for ch := range got {
					got[ch] = append(got[ch], block[ch]...)
				}
			}
			for ch, signal := range got {
				if len(signal) != test.frames {
					t.Fatalf("channel %d decoded %d samples, want %d", ch, len(signal), test.frames)
				}
				var energy, noise float64
				for i, value := range want[ch] {
					delta := float64(signal[test.skip+i] - value)
					noise += delta * delta
					energy += float64(value) * float64(value)
				}
				if snr := 10 * math.Log10(energy/noise); !(snr >= 30) {
					t.Fatalf("channel %d signal-to-noise ratio %.1f dB, want at least 30 dB", ch, snr)
				}
			}
		})
	}
}
