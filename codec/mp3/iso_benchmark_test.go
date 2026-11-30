package mp3_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp3"
	_ "github.com/BeatGlow/audio/codec/wave"
	core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/waveform"
)

type isoMP3Case struct {
	id, bitstreamHash, referenceHash string
	rate, channels                   int
	samples, referenceSamples        int
}

var isoMP3Cases = []isoMP3Case{
	{"l3_10101", "965065cdcac3f45a61a9f54b4f94d59d0334f4b5cb74840a5aec7d405e2e050f", "01542019a93ebb46bc6e708e7a61461d2326c06decd8baf65feeeb6ac9af5ba9", 32000, 1, 172800, 171648},
	{"l3_10102", "a64212281a8896d90e00f06c9b21f2c8f21ef9cb7367cae692a92ea421984441", "4932c905e0ed52b01b24521d083b49a8656b75352909937b9de160ef14e72d3d", 44100, 1, 472320, 471168},
	{"l3_10103", "dd0383075710570648b8961f3cd0ce692f07a679b265fc4997e50883b3958299", "3ff2af391ee0ad8c0afcd43052b0ebadb892b7c5a18aaf728cb8680e8f0dbbbd", 48000, 1, 172800, 171648},
	{"l3_10105", "1d12956840638bf6b81164fc510c3e8269eeb038a51dc4548469e21a71e52b69", "f1eae3697a579729e1577539f2b48987d8ea81a18dcfad6a759c8d6aeb5a2358", 44100, 1, 73728, 72576},
	{"l3_10202", "21999b77716aeba047c7f55c2c1ce17b54c780b6dc007912f251b7ea189676ef", "31c8ec878b5aaa5f9d2d92602b8eb384abc7bc477b40dd00f6e8a6b2ee3cae23", 44100, 2, 34560, 33408},
	{"l3_20245", "384ccca2d558a3505bb2e7c2860e12aa3b651473ace655cda3a2c8cfb1b2fc53", "22f224b6a56bdf252a515c6b5645d5731b1d33b3a2466fded374b3ac8e129ca2", 22050, 2, 473472, 473472},
	{"l3_25208", "c53b18b20ccc21a2c6bcdfdd271142fd54785d512ff195e82df19e84b3fce364", "b8d4e45db5fa80deec45de7da069c4d14e73f6d470fa845bb375649563c74a9e", 11025, 2, 80640, 80640},
}

func isoMP3Fixture(t testing.TB, name, hash string) []byte {
	t.Helper()
	dir := os.Getenv("BEATGLOW_MP3_ISO_DIR")
	if dir == "" {
		t.Skip("set BEATGLOW_MP3_ISO_DIR to the ISO Layer III fixtures")
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != hash {
		t.Fatalf("%s SHA-256 = %s, want %s", name, got, hash)
	}
	return data
}

func openISOInput(t testing.TB, input []byte, fixture isoMP3Case) audio.Decoder[float32] {
	t.Helper()
	decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	format := decoder.PCMFormat()
	if format.RateHz != fixture.rate || len(format.Layout) != fixture.channels {
		t.Fatalf("PCM format = %+v, want %d Hz and %d channels", format, fixture.rate, fixture.channels)
	}
	return decoder
}

func readISOInput(t testing.TB, decoder audio.Decoder[float32], channels, samples int) audio.Buffer[float32] {
	t.Helper()
	defer func() {
		if err := decoder.Close(); err != nil {
			t.Error(err)
		}
	}()
	pcm := make(audio.Buffer[float32], channels)
	for ch := range pcm {
		pcm[ch] = make([]float32, samples+1)
	}
	n, err := decoder.ReadFrames(pcm)
	if n != samples || !errors.Is(err, io.EOF) {
		t.Fatalf("decoded %d samples and %v, want %d and EOF", n, err, samples)
	}
	for ch := range pcm {
		pcm[ch] = pcm[ch][:n]
	}
	return pcm
}

func TestMP3ISOReference(t *testing.T) {
	for _, fixture := range isoMP3Cases {
		t.Run(fixture.id, func(t *testing.T) {
			input := isoMP3Fixture(t, fixture.id+".mpg", fixture.bitstreamHash)
			ref := isoMP3Fixture(t, fixture.id+".wav", fixture.referenceHash)
			got := readISOInput(t, openISOInput(t, input, fixture), fixture.channels, fixture.samples)
			want := readISOInput(t, openISOInput(t, ref, fixture), fixture.channels, fixture.referenceSamples)
			var squared, peak float64
			for ch := range want {
				for i, sample := range want[ch] {
					delta := float64(got[ch][i]) - float64(sample)
					squared += delta * delta
					peak = max(peak, math.Abs(delta))
				}
			}
			// Some MPEG-1 fixtures have one full frame after the reference
			// WAV ends. Check all reference samples and the total stream count.
			rms := math.Sqrt(squared / float64(fixture.referenceSamples*fixture.channels))
			if !(rms < math.Ldexp(1, -15)/math.Sqrt(12) && peak <= math.Ldexp(1, -14)) {
				t.Fatalf("ISO PCM difference: RMS %g, peak %g", rms, peak)
			}
		})
	}
}

func BenchmarkMP3ISOFrames(b *testing.B) {
	for _, fixture := range isoMP3Cases {
		b.Run(fixture.id, func(b *testing.B) {
			input := isoMP3Fixture(b, fixture.id+".mpg", fixture.bitstreamHash)
			b.ReportAllocs()
			b.SetBytes(int64(len(input)))
			var decoder core.LayerIIIPCMDecoder
			var pcm [2304]float32
			for b.Loop() {
				decoder.Reset()
				samples := 0
				for remaining := input; len(remaining) != 0; {
					frame, err := decoder.DecodeFrame(remaining, pcm[:])
					if err != nil {
						b.Fatal(err)
					}
					samples += frame.Samples
					remaining = remaining[frame.Bytes:]
				}
				if samples != fixture.samples {
					b.Fatalf("decoded %d samples, want %d", samples, fixture.samples)
				}
			}
			reportISOAudioRate(b, fixture.samples, fixture.rate)
		})
	}
}

func BenchmarkMP3ISOStream(b *testing.B) {
	for _, fixture := range isoMP3Cases {
		b.Run(fixture.id, func(b *testing.B) {
			input := isoMP3Fixture(b, fixture.id+".mpg", fixture.bitstreamHash)
			b.ReportAllocs()
			b.SetBytes(int64(len(input)))
			for b.Loop() {
				decoder := openISOInput(b, input, fixture)
				samples := 0
				for {
					block, err := decoder.NextBlock()
					samples += block.Frames()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				if err := decoder.Close(); err != nil || samples != fixture.samples {
					b.Fatalf("decoded %d samples and closed with %v, want %d samples", samples, err, fixture.samples)
				}
			}
			reportISOAudioRate(b, fixture.samples, fixture.rate)
		})
	}
}

func BenchmarkMP3ISOWaveform(b *testing.B) {
	for _, fixture := range isoMP3Cases {
		b.Run(fixture.id, func(b *testing.B) {
			input := isoMP3Fixture(b, fixture.id+".mpg", fixture.bitstreamHash)
			b.ReportAllocs()
			b.SetBytes(int64(len(input)))
			for b.Loop() {
				peaks, err := waveform.WaveForm(b.Context(), bytes.NewReader(input), int64(len(input)), waveform.Options{})
				if err != nil || len(peaks) != 2048 {
					b.Fatalf("waveform returned %d points and %v", len(peaks), err)
				}
			}
			reportISOAudioRate(b, fixture.samples, fixture.rate)
		})
	}
}

func BenchmarkMP3ISOEncode(b *testing.B) {
	for _, fixture := range isoMP3Cases {
		if fixture.id != "l3_10103" && fixture.id != "l3_10202" {
			continue
		}
		b.Run(fixture.id, func(b *testing.B) {
			ref := isoMP3Fixture(b, fixture.id+".wav", fixture.referenceHash)
			decoder := openISOInput(b, ref, fixture)
			format := decoder.PCMFormat()
			format.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
			pcm := readISOInput(b, decoder, fixture.channels, fixture.referenceSamples)
			options := audio.WithEncodeFrameCount(int64(pcm.Frames()))
			b.ReportAllocs()
			b.SetBytes(int64(pcm.Frames() * fixture.channels * 4))
			for b.Loop() {
				encoder, err := audio.NewEncoder[float32](b.Context(), io.Discard, mp3.CBR{}, format, options)
				if err != nil {
					b.Fatal(err)
				}
				if n, err := encoder.WriteFrames(pcm); err != nil || n != pcm.Frames() {
					b.Fatalf("encoded %d samples and %v", n, err)
				}
				if err := encoder.Close(); err != nil {
					b.Fatal(err)
				}
			}
			reportISOAudioRate(b, pcm.Frames(), fixture.rate)
		})
	}
}

func reportISOAudioRate(b *testing.B, samples, rate int) {
	b.ReportMetric(float64(samples)*float64(b.N)/float64(rate)/b.Elapsed().Seconds(), "audio-s/s")
}
