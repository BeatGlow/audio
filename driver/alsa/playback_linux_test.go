//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"
)

func TestPlaybackCanContinueAfterAnUnderrunWhileWaiting(t *testing.T) {
	var played []int16
	state := -int(syscall.EAGAIN)
	backend := &alsaPlaybackPCM{
		api: &playbackAPI{
			writei: func(_ uintptr, data unsafe.Pointer, frames uint) int {
				if state != 0 {
					return state
				}
				played = append(played, unsafe.Slice((*int16)(data), int(frames)*2)...)
				return int(frames)
			},
			wait: func(uintptr, int32) int32 {
				state = -int(syscall.EPIPE)
				return int32(state)
			},
			prepare: func(uintptr) int32 {
				state = 0
				return 0
			},
			close: func(uintptr) int32 { return 0 },
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	playback := newPlayback[int16](ctx, backend, audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 16,
		},
	}, 64)
	t.Cleanup(func() {
		if err := playback.Close(); err != nil {
			t.Error(err)
		}
	})

	n, err := playback.WriteFrames(audio.Buffer[int16]{{1, 2}, {-3, -4}})
	want := []int16{1, -3, 2, -4}
	if n != 2 || err != nil || !slices.Equal(played, want) {
		t.Fatalf(
			"WriteFrames() after underrun wrote %d frames, audio %v, error %v; want 2, %v, nil",
			n,
			played,
			err,
			want,
		)
	}
}
