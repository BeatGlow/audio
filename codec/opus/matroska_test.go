package opus_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/matroska"
	"github.com/BeatGlow/audio/codec/opus"
	"github.com/BeatGlow/audio/tag"
)

func TestMatroskaOpusPreservesDurationAtInputRateAndAfterRescaling(t *testing.T) {
	for _, test := range []struct {
		name         string
		rate, frames int
		webm         bool
	}{
		{name: "empty WebM", rate: 8000, webm: true},
		{name: "16 kHz WebM with a tail past the codec delay", rate: 16000, frames: 319, webm: true},
		{name: "48 kHz Matroska with a one-frame tail", rate: 48000, frames: 1921},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			format := audio.Format{
				RateHz: test.rate, Layout: audio.MonoLayout,
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}
			meta := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Opus tone"}}}, nil)
			enc, err := audio.NewEncoder[float32](t.Context(), &output, opus.Matroska{WebM: test.webm}, format,
				audio.WithEncodeFrameCount(int64(test.frames)), audio.WithEncodeMetadata(meta))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = enc.Abort() })
			signal := make([]float32, test.frames)
			for i := range signal {
				signal[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/float64(test.rate)))
			}
			if n, err := enc.WriteFrames(audio.Buffer[float32]{signal}); n != test.frames || err != nil {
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
			if rate := dec.PCMFormat().RateHz; rate != 48000 {
				t.Fatalf("decoded rate = %d, want 48000", rate)
			}
			if title := dec.Metadata().Title(); title != "Opus tone" {
				t.Errorf("decoded title = %q", title)
			}
			want := test.frames * (48000 / test.rate)
			got := make([]float32, want+1)
			if n, err := dec.ReadFrames(audio.Buffer[float32]{got}); n != want || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames with %v, want %d and EOF", n, err, want)
			}
			if want > 0 {
				var energy float64
				for _, sample := range got[:want] {
					energy += float64(sample * sample)
				}
				if energy/float64(want) < 0.02 {
					t.Errorf("decoded tone has mean power %g", energy/float64(want))
				}
			}
		})
	}
}
