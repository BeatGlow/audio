//go:build !ios

package coreaudio_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/driver/coreaudio"
)

func TestOpenPlayback_RejectsEncodingAndLayoutThatNeedConversion(t *testing.T) {
	for _, test := range []struct {
		name     string
		layout   audio.Layout
		encoding audio.Encoding
	}{
		{
			"signed encoding for float32 playback",
			audio.Layout{audio.Mono},
			audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 32,
			},
		},
		{
			"reversed stereo",
			audio.Layout{
				audio.FrontRight,
				audio.FrontLeft,
			},
			audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, err := coreaudio.OpenPlayback[float32](t.Context(), audio.Format{
				RateHz:   48000,
				Layout:   test.layout,
				Encoding: test.encoding,
			}, coreaudio.PlaybackOptions{})
			if p != nil || !errors.Is(err, audio.ErrFormat) {
				t.Fatalf("incompatible playback opened: playback %v, error %v", p, err)
			}
		})
	}
}

func TestIdlePlaybackReportsFormatAndReleasesQueueOnClose(t *testing.T) {
	format := audio.Format{
		RateHz: 44100,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	p, err := coreaudio.OpenPlayback[float32](
		t.Context(),
		format,
		coreaudio.PlaybackOptions{
			BlockFrames:  64,
			QueueBuffers: 2,
		},
	)
	if err != nil {
		var status *coreaudio.StatusError
		if errors.As(err, &status) && status.Status == -66680 { // kAudioQueueErr_InvalidDevice
			t.Skipf("no default CoreAudio device: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("close AudioQueue: %v", err)
		}
	})
	got := p.PCMFormat()
	if !got.Equal(format) {
		t.Fatalf("queue input format = %+v, want %+v", got, format)
	}
	if got := p.PreferredBlockFrames(); got != 64 {
		t.Fatalf("preferred block frames = %d, want 64", got)
	}
	if n, err := p.WriteFrames(audio.Buffer[float32]{{1}, nil}); n != 0 || !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("uneven planes wrote %d frames, error %v", n, err)
	}
	if err := p.Drain(); err != nil {
		t.Fatalf("drain idle playback: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("close idle playback: %v", err)
	}
	if n, err := p.WriteFrames(audio.Buffer[float32]{{1}, {1}}); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed sink wrote %d frames, error %v", n, err)
	}
}

func TestOpenPlaybackRejectsNilContextBeforeOpeningDevice(t *testing.T) {
	var ctx context.Context
	if p, err := coreaudio.OpenPlayback[float32](ctx, audio.Format{}, coreaudio.PlaybackOptions{}); p != nil ||
		!errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context CoreAudio playback returned %v, %v", p, err)
	}
}

func TestOpenPlayback_RejectsIntegerDepthsTheSampleTypeCannotCarry(t *testing.T) {
	format := func(bits int) audio.Format {
		return audio.Format{
			RateHz:   48000,
			Layout:   audio.Layout{audio.Mono},
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
		}
	}
	for _, tc := range []struct {
		name string
		open func() (any, error)
	}{
		{"12-bit int16", func() (any, error) {
			return coreaudio.OpenPlayback[int16](t.Context(), format(12), coreaudio.PlaybackOptions{})
		}},
		{"20-bit int32", func() (any, error) {
			return coreaudio.OpenPlayback[int32](t.Context(), format(20), coreaudio.PlaybackOptions{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := tc.open()
			if !errors.Is(err, audio.ErrFormat) {
				t.Fatalf("got %v, %v; want audio.ErrFormat", p, err)
			}
		})
	}
}
