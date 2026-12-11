package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// ba play decodes into the sample type that reaches the device without a
// conversion: int16 up to 16 bits, int32 up to 32 bits, float32 otherwise.
func TestPlaybackSample_PicksTypeThatNeedsNoDeviceConversion(t *testing.T) {
	for _, tc := range []struct {
		name     string
		encoding audio.Encoding
		want     playSample
	}{
		{"pcm8", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, playInt16},
		{"pcm16", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, playInt16},
		{"pcm17", audio.Encoding{Kind: audio.SignedPCM, Bits: 17}, playInt32},
		{"pcm24", audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, playInt32},
		{"pcm32", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, playInt32},
		{"pcm33", audio.Encoding{Kind: audio.SignedPCM, Bits: 33}, playFloat32},
		{"float32", audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, playFloat32},
		{"float64", audio.Encoding{Kind: audio.FloatPCM, Bits: 64}, playFloat32},
		{"unsigned", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, playFloat32},
		{"zero", audio.Encoding{}, playFloat32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := playbackSample(tc.encoding); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// ba play picks one sample type for MIDI input with and without --midi-bank: both
// paths render the synth mix in float and round once, so the type follows
// the probed stream and is not narrowed to int16 for a bank.
func TestPlaybackSampleFor_MIDIIsFloat(t *testing.T) {
	for _, path := range []string{scaleMIDI, "../../testdata/midi/info-dls.rmi"} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := media.Probe(t.Context(), f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got := playbackSampleFor(info); got != playFloat32 {
			t.Errorf("%s: playback sample = %d, want float32 (%d)", path, got, playFloat32)
		}
	}
}

func TestPlayReplayGainRejectsBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown mode", []string{"play", "--replaygain", "loud", "song.flac"}, "--replaygain must be off, track or album"},
		{"preamp without mode", []string{"play", "--replaygain-preamp", "3", "song.flac"}, "--replaygain-preamp applies to --replaygain"},
		{"live input", []string{"play", "--midi-in", "hw:0,0,0", "--replaygain", "track"}, "--replaygain applies to file playback only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := newCommand(io.Discard, io.Discard).Run(t.Context(), append([]string{"ba"}, tc.args...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
