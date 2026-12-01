package waveform_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/waveform"
)

func ExampleWaveForm() {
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
	peaks, err := waveform.WaveForm(ctx, input, info.Size(), waveform.Options{})
	if err != nil {
		panic(err)
	}

	formatCodec, formatRate := audio.ReadSourceFormat(input)
	fmt.Printf("%s at %d Hz, %d stereo peaks\n", formatCodec, formatRate, len(peaks))
	// Output: AAC at 44100 Hz, 2048 stereo peaks
}

func ExampleWaveFormWithMatroskaPacketLimit() {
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
	peaks, err := waveform.WaveFormWithMatroskaPacketLimit(
		ctx,
		input,
		info.Size(),
		waveform.Options{},
		1,
	)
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
		_, err := waveform.WaveForm(ctx, input, 64, waveform.Options{})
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
