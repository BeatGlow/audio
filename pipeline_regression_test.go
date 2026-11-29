package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/driver/alsa"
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

func TestDecodeAndMixAcceptNilContext(t *testing.T) {
	var ctx context.Context
	data := alacTestWAV([][]int32{{24, 42}}, 16)
	decoder, err := audio.NewDecoder[int16](ctx, bytes.NewReader(data))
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
	if err := mixer.Run(ctx); err != nil || !bytes.Equal(output.Bytes(), []byte{24, 0, 42, 0}) {
		t.Fatalf("nil-context mix wrote %v, error %v", output.Bytes(), err)
	}
}

func TestArtworkReadAcceptsNilContext(t *testing.T) {
	artwork := audio.NewArtwork("image/png", audio.ArtworkFront, "cover", 5,
		func(ctx context.Context) (io.ReadCloser, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewBufferString("cover")), nil
		})
	var ctx context.Context
	reader, err := artwork.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	if data, err := io.ReadAll(reader); err != nil || string(data) != "cover" {
		t.Fatalf("nil-context artwork read %q, error %v", data, err)
	}
}

func TestContextAwareAdapterAcceptsNilContext(t *testing.T) {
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
	if n, err := converted.(audio.ContextSource[float32]).ReadFramesContext(ctx, dst); n != 2 ||
		err != nil || dst[0][0] != 0.25 || dst[0][1] != 0.5 {
		t.Fatalf("nil-context adapter read %d frames into %v, error %v", n, dst, err)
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

func TestPlaybackEntriesValidateWithNilContext(t *testing.T) {
	var ctx context.Context
	// The malformed formats must be rejected before opening a physical device.
	if sink, err := driver.OpenPlayback(ctx, 0, 2); sink != nil || !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("default playback accepted an invalid sample rate: %v, %v", sink, err)
	}
	if sink, err := alsa.OpenPlayback[int16](ctx, alsa.PlaybackConfig{}); sink != nil || err == nil {
		t.Fatalf("ALSA playback accepted an invalid config: %v, %v", sink, err)
	}
}
