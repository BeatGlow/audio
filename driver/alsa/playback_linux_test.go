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
	if got := backend.xruns.Load(); got != 1 {
		t.Fatalf("recovered %d underruns, want 1", got)
	}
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

// Sound server plugins such as pipewire and pulse accept any channel map, so
// a map they report must not count as the device's own positions. Otherwise
// MixAuto would hand them a downmix they do without normalization.
func TestSoundServer_DetectsExternalIOPlugins(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pcmType func(uintptr) int32
		want    bool
	}{
		{"ioplug such as pipewire", func(uintptr) int32 { return pcmTypeIOPlug }, true},
		{"file plugin", func(uintptr) int32 { return 3 }, false},
		{"hw", func(uintptr) int32 { return 0 }, false},
		{"alsa-lib without snd_pcm_type", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pcm := &alsaPlaybackPCM{api: &playbackAPI{pcmType: tc.pcmType}}
			if got := pcm.soundServer(); got != tc.want {
				t.Fatalf("soundServer() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A nonblocking hw PCM keeps returning EAGAIN from snd_pcm_drain after the
// stream has drained. Drain must notice the state change instead of waiting
// until the context ends, or every track on a hw: device hangs at its end.
func TestDrain_ReturnsOnceHWPCMLeavesDraining(t *testing.T) {
	states := []int32{pcmStateDraining, pcmStateDraining, 1} // then SETUP
	prepared := false
	backend := &alsaPlaybackPCM{api: &playbackAPI{
		drain: func(uintptr) int32 { return -int32(syscall.EAGAIN) },
		state: func(uintptr) int32 {
			state := states[0]
			if len(states) > 1 {
				states = states[1:]
			}
			return state
		},
		prepare: func(uintptr) int32 { prepared = true; return 0 },
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	if err := backend.drain(ctx, 0); err != nil {
		t.Fatalf("drain() = %v, want nil once the PCM is back in SETUP", err)
	}
	if !prepared {
		t.Fatal("drain() did not prepare the PCM for the next stream")
	}
}

// Devices such as snd-aloop drop the last few milliseconds before a drain
// completes. Drain pads written audio with silence so that only silence is
// lost, and leaves an idle PCM untouched.
func TestDrain_PadsWrittenAudioWithSilence(t *testing.T) {
	const tail = 3
	var played []int16
	var drained []int // len(played) at each snd_pcm_drain call
	backend := &alsaPlaybackPCM{
		api: &playbackAPI{
			writei: func(_ uintptr, data unsafe.Pointer, frames uint) int {
				played = append(played, unsafe.Slice((*int16)(data), int(frames)*2)...)
				return int(frames)
			},
			toBytes: func(_ uintptr, frames int) int { return frames * 4 },
			silence: func(_ int32, data unsafe.Pointer, samples uint) int32 {
				samplesOut := unsafe.Slice((*int16)(data), samples)
				for i := range samplesOut {
					samplesOut[i] = 7 // marks silence
				}
				return 0
			},
			drain:   func(uintptr) int32 { drained = append(drained, len(played)); return 0 },
			prepare: func(uintptr) int32 { return 0 },
		},
		channels: 2,
		tail:     tail,
	}
	ctx := t.Context()

	audio := []int16{1, -1, 2, -2}
	if _, err := backend.writeFrames(ctx, 0, unsafe.Pointer(&audio[0]), 2); err != nil {
		t.Fatal(err)
	}
	if err := backend.drain(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := backend.drain(ctx, 0); err != nil {
		t.Fatal(err)
	}

	want := []int16{1, -1, 2, -2, 7, 7, 7, 7, 7, 7}
	if !slices.Equal(played, want) {
		t.Fatalf("played %v, want the audio and then %d frames of silence %v", played, tail, want)
	}
	if !slices.Equal(drained, []int{len(want), len(want)}) {
		t.Fatalf("snd_pcm_drain saw %v samples played, want %v: silence goes before the drain, and only once", drained, []int{len(want), len(want)})
	}
}
