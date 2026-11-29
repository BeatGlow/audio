package audio_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

func TestMixerCancellationStopsPendingPCM(t *testing.T) {
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 16,
		},
	}
	for _, test := range []struct {
		name      string
		endpoints func(t *testing.T, wait func(context.Context)) (audio.Source[int16], audio.Sink[int16])
	}{
		{
			"legacy read returns EOF after caller unblocks it",
			func(_ *testing.T, wait func(context.Context)) (audio.Source[int16], audio.Sink[int16]) {
				return finalEOFSource{
					format,
					func() { wait(context.Background()) },
				}, &testPCMSink{format: format}
			},
		},
		{
			"context source unblocks",
			func(_ *testing.T, wait func(context.Context)) (audio.Source[int16], audio.Sink[int16]) {
				return &waitingSource{
					testPCMSource{format: format},
					wait,
				}, &testPCMSink{format: format}
			},
		},
		{
			"context source stays interruptible through PCM adapters",
			func(t *testing.T, wait func(context.Context)) (audio.Source[int16], audio.Sink[int16]) {
				inputFormat := format
				inputFormat.RateHz = 24000
				source := &waitingSource{
					testPCMSource{format: inputFormat},
					wait,
				}
				rated, err := audio.ResampleSource(source, format.RateHz)
				if err != nil {
					t.Fatal(err)
				}
				mapped, err := audio.MapChannels(rated, format.Layout, [][]float64{{0.5}})
				if err != nil {
					t.Fatal(err)
				}
				floats, err := audio.ConvertSource[float32](mapped, audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 32,
				})
				if err != nil {
					t.Fatal(err)
				}
				converted, err := audio.ConvertSource[int16](floats, format.Encoding)
				if err != nil {
					t.Fatal(err)
				}
				return converted, &testPCMSink{format: format}
			},
		},
		{
			"context sink unblocks",
			func(_ *testing.T, wait func(context.Context)) (audio.Source[int16], audio.Sink[int16]) {
				source := &testPCMSource{
					format: format,
					values: []int16{1000},
					chunk:  1,
				}
				return source, &waitingSink{
					testPCMSink{format: format},
					wait,
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			unblock := make(chan struct{})
			release := func() {
				select {
				case <-unblock:
				default:
					close(unblock)
				}
			}
			defer release()
			source, sink := test.endpoints(t, func(ctx context.Context) {
				close(started)
				select {
				case <-ctx.Done():
				case <-unblock:
				}
			})
			mixer, err := audio.NewMixer(sink, source)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- mixer.Run(ctx) }()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("mixer returned before it used the blocking endpoint: %v", err)
			case <-time.After(time.Second):
				t.Fatal("mixer did not reach the blocking endpoint")
			}
			cancel()
			if _, legacy := source.(finalEOFSource); legacy {
				release()
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Run returned %v, want context.Canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("canceled mixer remained blocked")
			}
		})
	}
}

type finalEOFSource struct {
	format audio.Format
	wait   func()
}

func (s finalEOFSource) PCMFormat() audio.Format { return s.format }

func (s finalEOFSource) ReadFrames(audio.Buffer[int16]) (int, error) {
	s.wait()
	return 0, io.EOF
}

type waitingSource struct {
	testPCMSource
	wait func(context.Context)
}

func (s *waitingSource) ReadFramesContext(ctx context.Context, _ audio.Buffer[int16]) (int, error) {
	s.wait(ctx)
	return 0, io.EOF
}

type waitingSink struct {
	testPCMSink
	wait func(context.Context)
}

func (s *waitingSink) WriteFramesContext(ctx context.Context, _ audio.Buffer[int16]) (int, error) {
	s.wait(ctx)
	return 0, ctx.Err()
}
