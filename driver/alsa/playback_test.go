package alsa

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"unsafe"

	"github.com/BeatGlow/audio"
)

func TestPlaybackKeepsChannelOrderAcrossShortWrites(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cancelAt  int
		want      []float32
		wantError error
	}{
		{
			name: "write all frames",
			want: []float32{0.5, -0.75, 0.25, -0.5, 1, -1},
		},
		{
			name:      "return prefix accepted before cancellation",
			cancelAt:  1,
			want:      []float32{0.5, -0.75},
			wantError: context.Canceled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			device := &shortPlaybackPCM{
				cancel:   cancel,
				cancelAt: tc.cancelAt,
			}
			playback := newPlayback[float32](ctx, device, audio.Format{
				RateHz: 48000,
				Layout: audio.Layout{
					audio.FrontRight,
					audio.FrontLeft,
				},
				Encoding: audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 32,
				},
			}, 2)

			reported := playback.PCMFormat()
			if !slices.Equal(reported.Layout, audio.Layout{
				audio.FrontRight,
				audio.FrontLeft,
			}) ||
				reported.RateHz != 48000 || playback.PreferredBlockFrames() != 2 {
				t.Fatalf("unexpected playback format %+v with period %d", reported, playback.PreferredBlockFrames())
			}
			reported.Layout[0] = audio.Mono
			source := audio.Buffer[float32]{{0.5, 0.25, 1}, {-0.75, -0.5, -1}}
			n, err := playback.WriteFrames(source)
			if n != len(tc.want)/2 || !errors.Is(err, tc.wantError) || !slices.Equal(device.played, tc.want) {
				t.Fatalf(
					"WriteFrames() wrote %d frames, audio %v, error %v; want %v, %v",
					n,
					device.played,
					err,
					tc.want,
					tc.wantError,
				)
			}

			if err := playback.Close(); err != nil {
				t.Fatal(err)
			}
			if n, err := playback.WriteFrames(source); n != 0 || !errors.Is(err, os.ErrClosed) {
				t.Fatalf("write after Close() = %d, %v; want 0, os.ErrClosed", n, err)
			}
		})
	}
}

type shortPlaybackPCM struct {
	cancel   context.CancelFunc
	cancelAt int
	played   []float32
}

func (p *shortPlaybackPCM) writeFrames(ctx context.Context, frames unsafe.Pointer, _ int) (int, error) {
	if p.cancelAt > 0 && len(p.played)/2 >= p.cancelAt {
		p.cancel()
		return 0, ctx.Err()
	}
	p.played = append(p.played, unsafe.Slice((*float32)(frames), 2)...)
	return 1, nil
}

func (*shortPlaybackPCM) drain(ctx context.Context) error { return ctx.Err() }
func (*shortPlaybackPCM) close() error                    { return nil }

func ExamplePlaybackSample() {
	// A named int16 type selects the device's signed 16-bit encoding.
	type sample int16

	// This example cancels before opening an ALSA device.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := OpenPlayback[sample](ctx, PlaybackConfig{
		RateHz:   48000,
		Channels: 2,
	})
	if !errors.Is(err, context.Canceled) {
		panic("expected the canceled open to stop before accessing hardware")
	}

	// Output:
}
