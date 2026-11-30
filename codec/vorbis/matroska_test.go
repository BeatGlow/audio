package vorbis_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/matroska"
	"github.com/BeatGlow/audio/codec/vorbis"
	"github.com/BeatGlow/audio/tag"
)

func TestMatroskaVorbisDropsOverlapPaddingAndPreservesDuration(t *testing.T) {
	for _, test := range []struct {
		name   string
		frames int
		webm   bool
	}{
		{name: "empty Matroska"},
		{name: "one-frame WebM", frames: 1, webm: true},
		{name: "partial tail in WebM", frames: 12347, webm: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			const rate = 44100
			var output bytes.Buffer
			format := audio.Format{
				RateHz: rate, Layout: audio.StereoLayout,
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}
			meta := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Vorbis tone"}}}, nil)
			enc, err := audio.NewEncoder[float32](t.Context(), &output, vorbis.Matroska{WebM: test.webm}, format,
				audio.WithEncodeFrameCount(int64(test.frames)), audio.WithEncodeMetadata(meta))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = enc.Abort() })
			left, right := make([]float32, test.frames), make([]float32, test.frames)
			for i := range left {
				left[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/rate))
			}
			if n, err := enc.WriteFrames(audio.Buffer[float32]{left, right}); n != test.frames || err != nil {
				t.Fatalf("wrote %d of %d input frames: %v", n, test.frames, err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			dec, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(output.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			if got := dec.PCMFormat().RateHz; got != rate {
				t.Fatalf("decoded rate = %d, want %d", got, rate)
			}
			if title := dec.Metadata().Title(); title != "Vorbis tone" {
				t.Errorf("decoded title = %q", title)
			}
			got := audio.Buffer[float32]{make([]float32, test.frames+1), make([]float32, test.frames+1)}
			if n, err := dec.ReadFrames(got); n != test.frames || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames with %v, want %d and EOF", n, err, test.frames)
			}
			if test.frames > rate/10 {
				var leftEnergy, rightEnergy float64
				for i := range test.frames {
					leftEnergy += float64(got[0][i] * got[0][i])
					rightEnergy += float64(got[1][i] * got[1][i])
				}
				if leftEnergy/float64(test.frames) < 0.02 || rightEnergy/float64(test.frames) > 0.001 {
					t.Errorf("decoded tone energy = left %g and right %g", leftEnergy, rightEnergy)
				}
			}
		})
	}
}
