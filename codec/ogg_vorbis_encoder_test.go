package codec_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/vorbis"
	"github.com/BeatGlow/audio/tag"
)

func TestOggVorbisPreservesDurationSpeakersAndComments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		rate   int
		frames int
		layout audio.Layout
	}{
		{name: "empty", rate: 8000, layout: audio.MonoLayout},
		{name: "one frame", rate: 44100, frames: 1, layout: audio.StereoLayout},
		{name: "5.1 stream with a partial tail", rate: 48000, frames: 73731, layout: audio.Surround51Layout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{
				RateHz: tc.rate, Layout: tc.layout,
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}
			fields := []tag.SourceTag{{Key: tag.Title, Values: []string{"Vorbis tone"}}}
			var note string
			if len(tc.layout) == 6 {
				note = strings.Repeat("a", 66000)
				fields = append(fields, tag.SourceTag{
					Namespace: "vorbis", Name: "DESCRIPTION", Values: []string{note},
				})
			}
			var output bytes.Buffer // A forward-only destination, with no declared frame count.
			enc, err := audio.NewEncoder[float32](t.Context(), &output, vorbis.Ogg{}, format,
				audio.WithEncodeMetadata(tag.NewMetadata(fields, nil)), audio.WithStrictEncodeMetadata())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = enc.Abort() })

			headers := encodedOggPages(t, output.Bytes())
			if first := headers[0]; first.flags != 2 || len(first.body) != 30 ||
				string(first.body[:7]) != "\x01vorbis" || !bytes.Equal(first.laces, []byte{30}) {
				t.Fatal("identification packet must be alone on the BOS page")
			}
			for _, header := range headers {
				if header.granule != 0 {
					t.Errorf("header page granule = %d, want 0", header.granule)
				}
			}
			if note != "" && len(headers) < 3 {
				t.Fatal("large comment did not span pages")
			}

			tone := func(frame int) float64 {
				return 0.5 * math.Sin(2*math.Pi*440*float64(frame)/float64(tc.rate))
			}
			headerBytes := output.Len()
			for start := 0; start < tc.frames; {
				count := min(tc.frames-start, 2053)
				block := make(audio.Buffer[float32], len(tc.layout))
				for ch, speaker := range tc.layout {
					block[ch] = make([]float32, count)
					if speaker == audio.FrontCenter {
						for i := range block[ch] {
							block[ch][i] = float32(tone(start + i))
						}
					}
				}
				if n, err := enc.WriteFrames(block); err != nil || n != count {
					t.Fatalf("WriteFrames accepted %d of %d frames: %v", n, count, err)
				}
				start += count
			}
			if note != "" && output.Len() == headerBytes {
				t.Fatal("encoder did not stream any audio pages before Close")
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			pages := encodedOggPages(t, output.Bytes())
			if len(pages) <= len(headers) || pages[len(headers)].body[0]&1 != 0 {
				t.Fatal("audio packets must begin on a fresh page")
			}
			end := pages[len(pages)-1]
			if end.flags&4 == 0 || end.granule != int64(tc.frames) {
				t.Fatalf("end page flags = %x, granule = %d, want EOS and %d", end.flags, end.granule, tc.frames)
			}
			if len(end.laces) == 0 || end.laces[len(end.laces)-1] == 255 {
				t.Fatal("EOS page is missing its final audio packet")
			}
			for _, size := range end.laces[:len(end.laces)-1] {
				if size < 255 {
					t.Fatal("EOS page has an earlier packet, so readers can misapply the end trim")
				}
			}

			dec, err := audio.NewDecoder[float32](t.Context(), &output)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			if title := dec.Metadata().Title(); title != "Vorbis tone" {
				t.Errorf("title = %q, want Vorbis tone", title)
			}
			if note != "" {
				var got string
				for _, field := range dec.Metadata().SourceTags() {
					if field.Namespace == "vorbis" && field.Name == "DESCRIPTION" {
						got = strings.Join(field.Values, "")
					}
				}
				if got != note {
					t.Errorf("decoded description length = %d, want %d", len(got), len(note))
				}
			}
			if rate := dec.PCMFormat().RateHz; rate != tc.rate {
				t.Errorf("decoded sample rate = %d, want %d", rate, tc.rate)
			}
			decoded := make(audio.Buffer[float32], len(tc.layout))
			for ch := range decoded {
				decoded[ch] = make([]float32, tc.frames+1)
			}
			if n, err := dec.ReadFrames(decoded); n != tc.frames || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames with %v, want %d and EOF", n, err, tc.frames)
			}
			if len(tc.layout) == 6 {
				for ch, speaker := range dec.PCMFormat().Layout {
					var energy, projection float64
					for i, sample := range decoded[ch][:tc.frames] {
						energy += float64(sample) * float64(sample)
						projection += float64(sample) * tone(i)
					}
					if speaker == audio.FrontCenter {
						if projection/float64(tc.frames) < 0.08 {
							t.Errorf("front center did not preserve the input tone: projection %g", projection)
						}
					} else if energy/float64(tc.frames) > 0.001 {
						t.Errorf("silent speaker %s has signal energy %g", speaker, energy)
					}
				}
			}
		})
	}
}

func TestOggVorbisRejectsUnsupportedConfigBeforeOutput(t *testing.T) {
	t.Parallel()
	artwork := tag.NewArtwork("image/png", tag.ArtworkFront, "", 20, func(context.Context) (io.ReadCloser, error) {
		t.Error("unsupported artwork was opened")
		return nil, io.EOF
	})
	for _, tc := range []struct {
		name    string
		encoder vorbis.Ogg
		layout  audio.Layout
		options []audio.EncodeOption
		want    error
	}{
		{name: "layout", layout: audio.StereoSubwooferLayout, want: audio.ErrFormat},
		{name: "quality", encoder: vorbis.Ogg{Quality: math.NaN()}, layout: audio.StereoLayout, want: audio.ErrUnsupportedEncodeOption},
		{
			name: "strict artwork", layout: audio.StereoLayout, want: audio.ErrUnsupportedEncodeOption,
			options: []audio.EncodeOption{
				audio.WithEncodeMetadata(tag.NewMetadata(nil, []tag.Artwork{artwork})),
				audio.WithStrictEncodeMetadata(),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{
				RateHz: 48000, Layout: tc.layout,
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}
			var output bytes.Buffer
			_, err := audio.NewEncoder[float32](t.Context(), &output, tc.encoder, format, tc.options...)
			if !errors.Is(err, tc.want) || output.Len() != 0 {
				t.Fatalf("open returned %v and wrote %d bytes, want %v and an untouched writer", err, output.Len(), tc.want)
			}
		})
	}
}

func TestOggVorbisQualityImprovesDecodedPCM(t *testing.T) {
	t.Parallel()
	const (
		rate   = 48000
		frames = 4099
	)
	format := audio.Format{
		RateHz: rate, Layout: audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
	var signalPower float64
	for i := range frames {
		time := float64(i) / rate
		pcm[0][i] = float32(0.5*math.Cos(2*math.Pi*440*time) +
			0.1*math.Sin(2*math.Pi*7230*time))
		pcm[1][i] = float32(0.3 * math.Sin(2*math.Pi*2330*time))
		for _, plane := range pcm {
			sample := float64(plane[i])
			signalPower += sample * sample
		}
	}

	var distortion [2]float64
	for i, quality := range []float64{-1, 10} {
		var output bytes.Buffer
		enc, err := audio.NewEncoder[float32](t.Context(), &output, vorbis.Ogg{Quality: quality}, format,
			audio.WithEncodeFrameCount(frames))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = enc.Abort() })
		for start := 0; start < frames; {
			end := min(start+373, frames)
			if n, err := enc.WriteFrames(audio.Buffer[float32]{pcm[0][start:end], pcm[1][start:end]}); err != nil || n != end-start {
				t.Fatalf("WriteFrames accepted %d of %d frames: %v", n, end-start, err)
			}
			start = end
		}
		if err := enc.Close(); err != nil {
			t.Fatal(err)
		}

		dec, err := audio.NewDecoder[float32](t.Context(), &output)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = dec.Close() })
		got := audio.Buffer[float32]{make([]float32, frames+1), make([]float32, frames+1)}
		if n, err := dec.ReadFrames(got); n != frames || !errors.Is(err, io.EOF) {
			t.Fatalf("quality %g: decoded %d frames with %v, want %d and EOF", quality, n, err, frames)
		}
		for ch, plane := range pcm {
			for frame, want := range plane {
				delta := float64(got[ch][frame]) - float64(want)
				distortion[i] += delta * delta
			}
		}
		snr := 10 * math.Log10(signalPower/distortion[i])
		if !(snr >= 30) {
			t.Errorf("quality %g: decoded signal-to-noise ratio = %.1f dB, want at least 30 dB", quality, snr)
		}
	}
	if distortion[1] >= distortion[0]/2 {
		t.Errorf("quality 10 distortion = %g, want less than half the quality -1 distortion %g", distortion[1], distortion[0])
	}
}
