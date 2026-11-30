package mp3_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/tag"
)

func TestCBRPreservesInputFrameCountAndAlignment(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rate     int
		layout   audio.Layout
		frames   int
		bitrate  int
		seekable bool
	}{
		{name: "known short stream on a forward-only writer", rate: 48000, layout: audio.StereoLayout, frames: 1, bitrate: 32},
		{name: "known partial frame on a forward-only writer", rate: 44100, layout: audio.StereoLayout, frames: 4609, bitrate: 320},
		{name: "unknown exact frame boundary on a seekable writer", rate: 48000, layout: audio.MonoLayout, frames: 4608, bitrate: 320, seekable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Gapless test"}}}, nil)
			options := []audio.EncodeOption{audio.WithEncodeMetadata(metadata)}
			var buffer bytes.Buffer
			var output io.Writer = &buffer
			var file *os.File
			prefix := []byte("preceding output")
			if tc.seekable {
				var err error
				file, err = os.Create(filepath.Join(t.TempDir(), "output"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = file.Close() })
				if _, err := file.Write(prefix); err != nil {
					t.Fatal(err)
				}
				output = file
			} else {
				options = append(options, audio.WithEncodeFrameCount(int64(tc.frames)))
			}

			format := audio.Format{
				RateHz: tc.rate, Layout: tc.layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}
			encoder, err := audio.NewEncoder[float32](t.Context(), output, mp3.CBR{BitrateKbps: tc.bitrate}, format, options...)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = encoder.Abort() })
			samples := make([]float32, tc.frames)
			for i := range samples {
				samples[i] = float32(0.4 * math.Cos(2*math.Pi*440*float64(i)/float64(tc.rate)))
			}
			var channels [2][]float32
			silence := make([]float32, tc.frames)
			for start := 0; start < tc.frames; {
				end := min(start+311, tc.frames)
				channels[0], channels[1] = samples[start:end], silence[start:end]
				n, err := encoder.WriteFrames(channels[:len(tc.layout)])
				if err != nil || n != end-start {
					t.Fatalf("wrote %d of %d frames: %v", n, end-start, err)
				}
				start = end
			}
			if err := encoder.Close(); err != nil {
				t.Fatal(err)
			}
			if err := encoder.Close(); err != nil {
				t.Fatal(err)
			}

			data := buffer.Bytes()
			if file != nil {
				info, err := file.Stat()
				if err != nil {
					t.Fatal(err)
				}
				position, err := file.Seek(0, io.SeekCurrent)
				if err != nil || position != info.Size() {
					t.Fatalf("output position %d, size %d: %v", position, info.Size(), err)
				}
				data, err = os.ReadFile(file.Name())
				if err != nil {
					t.Fatal(err)
				}
				var found bool
				data, found = bytes.CutPrefix(data, prefix)
				if !found || !bytes.HasPrefix(data, []byte("ID3")) {
					t.Fatal("patching the Info frame damaged the preceding bytes or ID3 header")
				}
			}
			decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewBuffer(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if title := decoder.Metadata().Title(); title != "Gapless test" {
				t.Errorf("decoded title = %q", title)
			}
			decoded := make(audio.Buffer[float32], len(tc.layout))
			for ch := range decoded {
				decoded[ch] = make([]float32, tc.frames+1)
			}
			n, err := decoder.ReadFrames(decoded)
			if n != tc.frames || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames with %v, want %d frames and EOF", n, err, tc.frames)
			}
			if len(decoded) == 2 {
				for i, v := range decoded[1][:n] {
					if v != 0 {
						t.Fatalf("silent right channel sample %d = %g", i, v)
					}
				}
			}
			if tc.frames > 1 {
				var errorPower, signalPower float64
				for i, got := range decoded[0][:n] {
					want := float64(samples[i])
					delta := float64(got) - want
					errorPower += delta * delta
					signalPower += want * want
				}
				if errorRatio := math.Sqrt(errorPower / signalPower); !(errorRatio < 0.25) {
					t.Fatalf("aligned tone's normalized RMS error = %g, want < 0.25", errorRatio)
				}
			}
		})
	}
}

func TestCBRRejectsUnavailableGaplessFrameCountWithoutWriting(t *testing.T) {
	format := audio.Format{
		RateHz: 44100, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	for _, tc := range []struct {
		name    string
		options []audio.EncodeOption
		err     error
	}{
		{name: "unknown length on pipe", err: audio.ErrEncodeSeekRequired},
		{name: "known empty stream", options: []audio.EncodeOption{audio.WithEncodeFrameCount(0)}, err: audio.ErrEncodeFrameCount},
		{name: "unrepresentable input length", options: []audio.EncodeOption{audio.WithEncodeFrameCount(math.MaxInt64)}, err: audio.ErrEncodeFrameCount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			_, err := audio.NewEncoder[float32](t.Context(), &output, mp3.CBR{}, format, tc.options...)
			if !errors.Is(err, tc.err) || output.Len() != 0 {
				t.Fatalf("NewEncoder error = %v, wrote %d bytes", err, output.Len())
			}
		})
	}

	t.Run("unknown seekable stream left empty", func(t *testing.T) {
		file, err := os.Create(filepath.Join(t.TempDir(), "empty"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		encoder, err := audio.NewEncoder[float32](t.Context(), file, mp3.CBR{}, format)
		if err != nil {
			t.Fatal(err)
		}
		if err := encoder.Close(); !errors.Is(err, audio.ErrEncodeFrameCount) {
			t.Fatalf("empty encoder close error = %v", err)
		}
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != 0 {
			t.Fatalf("empty encoder wrote %d bytes", info.Size())
		}
	})

}

func TestCBRReportsWhenAnAppendWriterCannotPatchGaplessInfo(t *testing.T) {
	format := audio.Format{
		RateHz: 44100, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	file, err := os.OpenFile(filepath.Join(t.TempDir(), "append"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	encoder, err := audio.NewEncoder[float32](t.Context(), file, mp3.CBR{}, format)
	if errors.Is(err, audio.ErrEncodeSeekRequired) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if n, err := encoder.WriteFrames(audio.Buffer[float32]{{0.25}}); n != 1 || err != nil {
		t.Fatalf("wrote %d of 1 frame: %v", n, err)
	}
	if err := encoder.Close(); !errors.Is(err, audio.ErrEncodeSeekRequired) {
		t.Fatalf("append-only encoder close error = %v", err)
	}
}

func TestCBRHigherBitratesReduceRoundTripErrorOnTonesAndTransients(t *testing.T) {
	const rate = 44_100
	const frames = 5 * rate / 4
	format := audio.Format{
		RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
	for ch, frequencies := range [2][3]float64{{317, 911, 71}, {503, 1237, 84}} {
		for i := range pcm[ch] {
			phase := 2 * math.Pi * float64(i) / rate
			pcm[ch][i] = float32(0.34*math.Sin(frequencies[0]*phase+0.21*float64(ch)) +
				0.19*math.Sin(frequencies[1]*phase+0.37) + 0.11*math.Sin(frequencies[2]*phase))
		}
		for _, center := range [...]int{rate / 7, rate / 2, rate * 9 / 10} {
			for d := -13; d <= 13; d++ {
				sign := 1 - 2*(d&1)
				pcm[ch][center+3*ch+d] += float32(0.20 * float64(sign) * math.Exp(-math.Abs(float64(d))/3.5))
			}
		}
	}

	previousError := math.Inf(1)
	for _, bitrate := range [...]int{128, 192, 320} {
		var output bytes.Buffer
		encoder, err := audio.NewEncoder[float32](t.Context(), &output, mp3.CBR{BitrateKbps: bitrate}, format,
			audio.WithEncodeFrameCount(frames))
		if err != nil {
			t.Fatalf("%d kb/s: %v", bitrate, err)
		}
		if n, err := encoder.WriteFrames(pcm); n != frames || err != nil {
			_ = encoder.Abort()
			t.Fatalf("%d kb/s: wrote %d of %d frames: %v", bitrate, n, frames, err)
		}
		if err := encoder.Close(); err != nil {
			t.Fatalf("%d kb/s: %v", bitrate, err)
		}
		decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewBuffer(output.Bytes()))
		if err != nil {
			t.Fatalf("%d kb/s: %v", bitrate, err)
		}
		decoded := audio.Buffer[float32]{make([]float32, frames+1), make([]float32, frames+1)}
		n, err := decoder.ReadFrames(decoded)
		closeErr := decoder.Close()
		if n != frames || !errors.Is(err, io.EOF) || closeErr != nil {
			t.Fatalf("%d kb/s: decoded %d of %d frames, read error %v, close error %v", bitrate, n, frames, err, closeErr)
		}
		var signalPower, errorPower float64
		for ch := range pcm {
			for i, expected := range pcm[ch] {
				actual := decoded[ch][i]
				delta := float64(actual) - float64(expected)
				errorPower += delta * delta
				signalPower += float64(expected) * float64(expected)
			}
		}
		// Require at least 38 dB source SNR and a measurable improvement at
		// each higher rate. The exact bitstream and book selection may vary.
		if !(errorPower < min(signalPower*1.6e-4, previousError*0.75)) {
			t.Fatalf("%d kb/s: SNR %.2f dB, error power %g (previous %g)", bitrate,
				10*math.Log10(signalPower/errorPower), errorPower, previousError)
		}
		previousError = errorPower
	}
}
