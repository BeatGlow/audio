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
