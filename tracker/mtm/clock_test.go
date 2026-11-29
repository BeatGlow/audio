package mtm

import (
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/tracker"
)

func TestRenaissanceEffectShortlyAfterRowChangeUsesNewRow(t *testing.T) {
	song := &Module{
		Channels: 1,
		Rows:     trackRows,
		Orders:   []uint8{0},
		Patterns: []Pattern{{1}},
		Tracks: []Track{{
			0: {
				Note:   24,
				Sample: 1,
				Effect: 0xf,
				Param:  150,
			},
			25: {
				Effect: 0xa,
				Param:  0x10,
			},
		}},
		Samples: []Sample{{
			Volume: 32,
			PCM:    audio.Buffer[float64]{make([]float64, 65536)},
		}},
	}
	replay, config, err := NewReplay[float32](song, RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.FrontLeft},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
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

func TestRenaissanceTremoloHoldsTheLastLevelWhenTheEffectEnds(t *testing.T) {
	song := &Module{
		Channels: 1,
		Rows:     trackRows,
		Orders:   []uint8{0},
		Patterns: []Pattern{{1}},
		Tracks: []Track{{
			0: {
				Note:   36,
				Sample: 1,
				Effect: 7,
				Param:  0xa3,
			},
			1: {
				Effect: 7,
				Param:  0xa3,
			},
			3: {
				Effect: 7,
				Param:  0xa3,
			},
		}},
		Samples: []Sample{{
			Volume:  32,
			LoopEnd: 1024,
			PCM:     audio.Buffer[float64]{make([]float64, 1024)},
		}},
	}
	replay, config, err := NewReplay[float32](song, RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.FrontLeft},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	// Logical gain decoded from the original editor's GF1 register 9.
	previous := 0
	for _, probe := range []struct{ frame, gain int }{
		{
			600,
			34,
		}, {
			1600,
			34,
		}, {
			2600,
			32,
		}, {
			3500,
			29,
		}, {
			4500,
			29,
		}, {
			5500,
			30,
		},
		{
			6500,
			33,
		}, {
			7400,
			34,
		}, {
			8400,
			33,
		}, {
			9400,
			30,
		}, {
			10300,
			29,
		}, {
			11300,
			29,
		},
		{
			13200,
			29,
		}, {
			17100,
			29,
		}, {
			18000,
			31,
		},
	} {
		rendered := make([]float32, probe.frame-previous)
		if n, err := player.ReadFrames(audio.Buffer[float32]{rendered}); n != len(rendered) || err != nil {
			t.Fatalf("ReadFrames ending at %d returned %d, %v", probe.frame, n, err)
		}
		if got, want := replay.gus.channels[0].volume, int(gusVolumeRegister[probe.gain]>>4); got != want {
			t.Errorf("GF1 volume at frame %d = %#x, want %#x", probe.frame, got, want)
		}
		previous = probe.frame
	}
}

func TestRenaissanceCombinedPortamentoStopsSlidingVolumeAtTheTarget(t *testing.T) {
	song := &Module{
		Channels: 2,
		Rows:     trackRows,
		Orders:   []uint8{0},
		Patterns: []Pattern{{1, 2}},
		Tracks: []Track{{
			{
				Note:   24,
				Sample: 1,
				Effect: 0,
				Param:  0x37,
			},
			{
				Effect: 1,
				Param:  3,
			},
			{
				Effect: 2,
				Param:  3,
			},
			{
				Note:   29,
				Sample: 1,
				Effect: 3,
				Param:  4,
			},
			{
				Effect: 5,
				Param:  1,
			},
			{
				Effect: 4,
				Param:  0x43,
			},
			{
				Effect: 6,
				Param:  1,
			},
		}, {{
			Effect: 15,
			Param:  136,
		}}},
		Samples: []Sample{{
			Volume:   48,
			FineTune: -3,
			LoopEnd:  1024,
			PCM:      audio.Buffer[float64]{make([]float64, 1024)},
		}},
	}
	replay, config, err := NewReplay[float32](song, RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.FrontLeft},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	// The bass in Frere Jacques reaches its pitch target at 534 ms.
	// The following 4xy holds its level and 6xy resumes the volume slide.
	previous := 0
	for _, probe := range []struct{ ms, gain int }{{
		520,
		44,
	}, {
		540,
		44,
	}, {
		560,
		44,
	}, {
		580,
		44,
	}, {
		710,
		43,
	}} {
		frame := 48 * probe.ms
		rendered := make([]float32, frame-previous)
		if n, err := player.ReadFrames(audio.Buffer[float32]{rendered}); n != len(rendered) || err != nil {
			t.Fatalf("ReadFrames ending at %d ms returned %d, %v", probe.ms, n, err)
		}
		if got, want := replay.gus.channels[0].volume, int(gusVolumeRegister[probe.gain]>>4); got != want {
			t.Errorf("GF1 volume at %d ms = %#x, want %#x", probe.ms, got, want)
		}
		previous = frame
	}
}

func TestRenaissancePortamentoRestartsOnlyAnAlreadyPitchedVoiceWithANewInstrument(t *testing.T) {
	samples := make([]Sample, 2)
	for i, level := range []float64{0.5, -0.5} {
		rendered := make([]float64, 1024)
		for j := range rendered {
			rendered[j] = level
		}
		samples[i] = Sample{
			Volume:  60,
			LoopEnd: 1024,
			PCM:     audio.Buffer[float64]{rendered},
		}
	}
	song := &Module{
		Channels: 1,
		Rows:     trackRows,
		Orders:   []uint8{0},
		Patterns: []Pattern{{1}},
		Tracks: []Track{{
			{
				Note:   36,
				Sample: 1,
				Effect: 3,
				Param:  4,
			},
			{
				Note:   36,
				Sample: 1,
			},
			{
				Note:   48,
				Sample: 2,
				Effect: 3,
				Param:  4,
			},
			{
				Sample: 1,
				Effect: 3,
			},
		}},
		Samples: samples,
	}
	replay, config, err := NewReplay[float32](song, RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.FrontLeft},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	rendered := make([]float32, 48*380)
	if n, err := player.ReadFrames(audio.Buffer[float32]{rendered}); n != len(rendered) || err != nil {
		t.Fatalf("ReadFrames returned %d, %v", n, err)
	}
	if rendered[48*100] != 0 || rendered[48*140] >= -0.02 || rendered[48*260] <= 0.02 || rendered[len(rendered)-1] <= 0.02 {
		t.Errorf("expected silence, original sample, then held new sample. Got %v", []float32{
			rendered[48*100], rendered[48*140], rendered[48*260], rendered[len(rendered)-1],
		})
	}
}
