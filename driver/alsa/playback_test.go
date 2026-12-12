package alsa

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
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

// noTransportPCM supplies the transport methods that the write tests do not use.
type noTransportPCM struct{}

func (noTransportPCM) generation() uint64                      { return 0 }
func (noTransportPCM) pause() error                            { return nil }
func (noTransportPCM) resume() error                           { return nil }
func (noTransportPCM) drop() error                             { return nil }
func (noTransportPCM) position() (int64, time.Duration, error) { return 0, 0, nil }

type shortPlaybackPCM struct {
	noTransportPCM
	cancel   context.CancelFunc
	cancelAt int
	played   []float32
}

func (p *shortPlaybackPCM) writeFrames(ctx context.Context, _ uint64, frames unsafe.Pointer, _ int) (int, error) {
	if p.cancelAt > 0 && len(p.played)/2 >= p.cancelAt {
		p.cancel()
		return 0, ctx.Err()
	}
	p.played = append(p.played, unsafe.Slice((*float32)(frames), 2)...)
	return 1, nil
}

func (*shortPlaybackPCM) drain(ctx context.Context, _ uint64) error { return ctx.Err() }
func (*shortPlaybackPCM) close() error                              { return nil }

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

// A sample type opens only the widths it can carry; the hardware format
// numbers are fixed by ALSA.
func TestPlaybackEncoding_RefusesWidthsTheSampleTypeCannotCarry(t *testing.T) {
	type pcm = audio.Encoding
	signed := func(bits int) pcm { return pcm{Kind: audio.SignedPCM, Bits: bits} }
	for _, tc := range []struct {
		name   string
		bits   int
		got    func(int) (audio.Encoding, error)
		want   pcm
		format sampleFormat
		fail   bool
	}{
		{"int16 default", 0, playbackEncoding[int16], signed(16), formatInt16, false},
		{"int16 explicit", 16, playbackEncoding[int16], signed(16), formatInt16, false},
		{"int16 wide", 24, playbackEncoding[int16], pcm{}, 0, true},
		{"int32 default", 0, playbackEncoding[int32], signed(32), formatInt32, false},
		{"int32 24", 24, playbackEncoding[int32], signed(24), formatInt24, false},
		{"int32 32", 32, playbackEncoding[int32], signed(32), formatInt32, false},
		{"int32 16", 16, playbackEncoding[int32], pcm{}, 0, true},
		{"float default", 0, playbackEncoding[float32], pcm{Kind: audio.FloatPCM, Bits: 32}, formatFloat32, false},
		{"float 24", 24, playbackEncoding[float32], pcm{}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.got(tc.bits)
			if (err != nil) != tc.fail || got != tc.want {
				t.Fatalf("playbackEncoding(%d) = %+v, %v; want %+v, fail=%v", tc.bits, got, err, tc.want, tc.fail)
			}
			if !tc.fail && playbackSampleFormat(got) != tc.format {
				t.Fatalf("playbackSampleFormat(%+v) = %v, want %v", got, playbackSampleFormat(got), tc.format)
			}
		})
	}
	if formatInt24 != 6 || formatInt32 != 10 || formatFloat32 != 14 {
		t.Fatal("hardware format numbers differ from ALSA S24_LE=6, S32_LE=10, FLOAT_LE=14")
	}
}

func TestPlaybackWriteFrames_PacksInt32SamplesAtTheConfiguredWidth(t *testing.T) {
	for _, tc := range []struct {
		bits int
		want []int32
	}{
		{32, []int32{1 << 30, -(1 << 30), 5, -6}},
		{24, []int32{1<<23 - 1, -(1 << 23), 5, -6}},
	} {
		t.Run(fmt.Sprintf("%d-bit", tc.bits), func(t *testing.T) {
			device := &int32PlaybackPCM{}
			format := audio.Format{
				RateHz:   48000,
				Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: tc.bits},
			}
			playback := newPlayback[int32](t.Context(), device, format, 4)
			t.Cleanup(func() { _ = playback.Close() })
			n, err := playback.WriteFrames(audio.Buffer[int32]{{1 << 30, 5}, {-(1 << 30), -6}})
			if n != 2 || err != nil || !slices.Equal(device.played, tc.want) {
				t.Fatalf("WriteFrames() = %d, %v, audio %v; want 2, nil, %v", n, err, device.played, tc.want)
			}
			if playback.HasChannelMap() {
				t.Fatal("HasChannelMap() = true before OpenPlayback set it")
			}
		})
	}
}

type int32PlaybackPCM struct {
	noTransportPCM
	played []int32
}

func (p *int32PlaybackPCM) writeFrames(_ context.Context, _ uint64, frames unsafe.Pointer, count int) (int, error) {
	p.played = append(p.played, unsafe.Slice((*int32)(frames), count*2)...)
	return count, nil
}

func (*int32PlaybackPCM) drain(ctx context.Context, _ uint64) error { return ctx.Err() }
func (*int32PlaybackPCM) close() error                              { return nil }

func TestLayoutFromPositions_RejectsDriverSpecificAndRepeatedPositions(t *testing.T) {
	got, err := layoutFromPositions([]uint32{3, 4, 7, 8})
	want := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("layoutFromPositions() = %v, %v; want %v", got, err, want)
	}
	for _, bad := range [][]uint32{{3, 3}, {1}, {1 << 17}, {99}} {
		if _, err := layoutFromPositions(bad); err == nil {
			t.Fatalf("layoutFromPositions(%v) succeeded", bad)
		}
	}
}

func TestDeviceLayout_RejectsNilContextAndNULName(t *testing.T) {
	if _, err := DeviceLayout(nil, ""); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Fatalf("nil context error = %v", err)
	}
	if _, err := DeviceLayout(t.Context(), "a\x00b"); err == nil {
		t.Fatal("NUL name accepted")
	}
}
