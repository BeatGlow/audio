package waveform_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func ExampleFile() {
	ctx := context.Background()
	input, err := os.Open("../testdata/aac-lc-stereo-44100.m4a")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	info, err := input.Stat()
	if err != nil {
		panic(err)
	}
	peaks, err := waveform.File(ctx, input, info.Size(), waveform.Options{})
	if err != nil {
		panic(err)
	}

	if _, err := input.Seek(0, io.SeekStart); err != nil {
		panic(err)
	}
	probe, err := media.Probe(ctx, input)
	if err != nil {
		panic(err)
	}
	stream := probe.Streams[0]
	fmt.Printf("%s at %d Hz, %d stereo peaks\n", stream.Codec, stream.Format.RateHz, len(peaks))
	// Output: aac at 44100 Hz, 2048 stereo peaks
}

func ExampleOptions_packetLimit() {
	ctx := context.Background()
	input, err := os.Open("../testdata/matroska-pcm-back-right.mka")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	info, err := input.Stat()
	if err != nil {
		panic(err)
	}
	// Allow this fixture's single audio packet.
	peaks, err := waveform.File(ctx, input, info.Size(), waveform.Options{PacketLimit: 1})
	if err != nil {
		panic(err)
	}
	fmt.Printf("%d stereo peaks\n", len(peaks))
	// Output: 2048 stereo peaks
}

func TestWaveFormReportsCancellationDuringRemoteRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := blockedWaveformInput{entered: make(chan struct{}, 1), resume: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := waveform.File(ctx, input, 64, waveform.Options{})
		done <- err
	}()
	<-input.entered
	cancel()
	close(input.resume)

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("waveform read returned %v after cancellation", err)
	}
}

type blockedWaveformInput struct {
	entered chan struct{}
	resume  chan struct{}
}

func (r blockedWaveformInput) ReadAt([]byte, int64) (int, error) {
	select {
	case r.entered <- struct{}{}:
	default:
	}
	<-r.resume
	return 0, io.EOF
}
