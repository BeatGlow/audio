package mtm

import (
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tracker"
)

func TestRenaissanceEffectShortlyAfterRowChangeUsesNewRow(t *testing.T) {
	song := &Module{
		Channels: 1, Rows: trackRows, Orders: []uint8{0}, Patterns: []Pattern{{1}},
		Tracks: []Track{{
			0:  {Note: 24, Sample: 1, Effect: 0xf, Param: 150},
			25: {Effect: 0xa, Param: 0x10},
		}},
		Samples: []Sample{{Volume: 32, PCM: audio.Buffer[float64]{make([]float64, 65536)}}},
	}
	replay, config, err := NewReplay[float32](song, RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.PCMFormat{
		RateHz: 48000, Layout: audio.ChannelLayout{audio.FrontLeft},
		Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}

	// GF1 timer 1 expires 80 microseconds after the row-25 timer interrupt.
	// The next expiry is 20.08 ms later, so the volume has advanced once.
	const frames = 123012
	if n, err := player.ReadFrames(audio.Buffer[float32]{make([]float32, frames)}); n != frames || err != nil {
		t.Fatalf("ReadFrames returned %d, %v", n, err)
	}
	if got, want := replay.gus.channels[0].volume, int(gusVolumeRegister[33]>>4); got != want {
		t.Errorf("GF1 volume = %#x, want %#x", got, want)
	}
}
