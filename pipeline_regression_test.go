package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/driver/alsa"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/waveform"
)

func TestRawMixerWritesTheFinalCompleteFrames(t *testing.T) {
	input := []byte{24, 0, 42, 0}
	format := monoPCM(pcmS16)
	source, err := audio.NewRawSource[int16](bytes.NewReader(input), format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	sink, err := audio.NewRawSink[int16](&output, format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	mixer, err := audio.NewMixer(sink, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := mixer.Run(t.Context()); err != nil || !bytes.Equal(output.Bytes(), input) {
		t.Fatalf("mix wrote %v, error %v; want %v", output.Bytes(), err, input)
	}
}

func TestDecodeReportsCancellationDuringFormatDetection(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input, writer := io.Pipe()
	t.Cleanup(func() { _ = input.Close() })
	t.Cleanup(func() { _ = writer.Close() })
	entered := make(chan struct{}, 1)
	result := make(chan error, 1)
	go func() {
		d, err := audio.NewDecoder[int16](ctx, observedInput{input, entered})
		if d != nil {
			_ = d.Close()
		}
		result <- err
	}()

	<-entered
	cancel()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("open after cancel returned %v", err)
	}
}

type observedInput struct {
	io.Reader
	entered chan<- struct{}
}

func (r observedInput) Read(p []byte) (int, error) {
	select {
	case r.entered <- struct{}{}:
	default:
	}
	return r.Reader.Read(p)
}

func TestDecodeAndMixRejectNilContextWithoutConsumingInput(t *testing.T) {
	var ctx context.Context
	data := alacTestWAV([][]int32{{24, 42}}, 16)
	input := bytes.NewReader(data)
	if decoder, err := audio.NewDecoder[int16](ctx, input); decoder != nil || !errors.Is(err, audio.ErrNilContext) || input.Len() != len(data) {
		t.Fatalf("nil context open returned %v, %v, with %d bytes remaining", decoder, err, input.Len())
	}
	decoder, err := audio.NewDecoder[int16](t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })

	var output bytes.Buffer
	sink, err := audio.NewRawSink[int16](&output, decoder.PCMFormat(), binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	mixer, err := audio.NewMixer(sink, decoder)
	if err != nil {
		t.Fatal(err)
	}
	if err := mixer.Run(ctx); !errors.Is(err, audio.ErrNilContext) || output.Len() != 0 {
		t.Fatalf("nil context mix wrote %v, error %v", output.Bytes(), err)
	}
	if err := mixer.Run(t.Context()); err != nil || !bytes.Equal(output.Bytes(), []byte{24, 0, 42, 0}) {
		t.Fatalf("mix after rejection wrote %v, error %v", output.Bytes(), err)
	}
}

func TestArtworkRejectsNilContext(t *testing.T) {
	artwork := audio.NewArtwork("image/png", audio.ArtworkFront, "cover", 5,
		func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewBufferString("cover")), nil
		})
	var ctx context.Context
	if reader, err := artwork.Open(ctx); reader != nil || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context artwork open returned %v, %v", reader, err)
	}
}

func TestContextAwareAdapterRejectsNilContextWithoutReading(t *testing.T) {
	source := contextPCM{&bufferedPCM[int16]{
		format:  monoPCM(pcmS16),
		samples: audio.Buffer[int16]{{8192, 16384}},
	}}
	converted, err := audio.ConvertSource[float32](source, pcmF32)
	if err != nil {
		t.Fatal(err)
	}
	var ctx context.Context
	dst := audio.Buffer[float32]{{0, 0}}
	adapter := converted.(audio.ContextSource[float32])
	if n, err := adapter.ReadFramesContext(ctx, dst); n != 0 || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context adapter returned %d frames, error %v", n, err)
	}
	if n, err := adapter.ReadFramesContext(t.Context(), dst); n != 2 || err != nil || dst[0][0] != 0.25 || dst[0][1] != 0.5 {
		t.Fatalf("adapter after rejection read %d frames into %v, error %v", n, dst, err)
	}
}

type contextPCM struct {
	*bufferedPCM[int16]
}

func (s contextPCM) ReadFramesContext(ctx context.Context, dst audio.Buffer[int16]) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return s.ReadFrames(dst)
}

func TestPlaybackEntriesRejectNilContext(t *testing.T) {
	var ctx context.Context
	// Reject nil before testing the format or opening a physical device.
	if sink, err := driver.OpenPlayback(ctx, 0, 2); sink != nil || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context default playback returned %v, %v", sink, err)
	}
	if sink, err := alsa.OpenPlayback[int16](ctx, alsa.PlaybackConfig{}); sink != nil || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context ALSA playback returned %v, %v", sink, err)
	}
}

func TestFileAPIsRejectNilContextBeforeOpeningInput(t *testing.T) {
	var ctx context.Context
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"metadata", func() error {
			_, err := codec.ReadMetadata(ctx, nil, 0)
			return err
		}},
		{"waveform", func() error {
			_, err := waveform.WaveForm(ctx, nil, 0, waveform.Options{})
			return err
		}},
		{"CUE track", func() error {
			_, err := waveform.WaveFormCUE(ctx, nil, "disc.cue", 1, waveform.Options{})
			return err
		}},
		{"CUE sheet", func() error {
			_, err := waveform.WaveFormsCUE(ctx, nil, "disc.cue", waveform.Options{})
			return err
		}},
		{"PCM instrument", func() error {
			_, err := synth.LoadPCMInstrument[float32](ctx, "clip.wav", synth.PCMFileOptions{})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); !errors.Is(err, audio.ErrNilContext) {
				t.Fatalf("nil context returned %v", err)
			}
		})
	}
}
