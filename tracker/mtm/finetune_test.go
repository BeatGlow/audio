package mtm

import (
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/tracker"
)

func TestRenaissanceFinetuneChangesTheSampleInChannelOrder(t *testing.T) {
	song := &Module{
		Channels: 3,
		Rows:     trackRows,
		Orders:   []uint8{0},
		Patterns: []Pattern{{1, 2, 1}},
		Tracks: []Track{
			{{
				Note:   24,
				Sample: 1,
			}, {
				Note:   24,
				Sample: 1,
			}, {Note: 24}, {Note: 24}},
			{1: {
				Note:   24,
				Sample: 1,
				Effect: 14,
				Param:  0x5f,
			}, 2: {
				Note:   24,
				Effect: 14,
				Param:  0x54,
			}},
		},
		Samples: []Sample{{
			Volume: 60,
			PCM:    audio.Buffer[float64]{make([]float64, 8192)},
		}},
	}
	replay, config, err := NewReplay[float32](song, RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.FrontLeft},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	player, err := tracker.NewReplayPlayer(format, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	// At 125 BPM, a row occupies 122.88 ms in this driver. Read through
	// each row boundary and inspect the GF1 steps used to play constant C.
	type point struct {
		frame int
		steps [3]uint32
	}
	read := func(points ...point) {
		t.Helper()
		last := 0
		for _, p := range points {
			buffer := audio.Buffer[float32]{make([]float32, p.frame-last)}
			if n, err := player.ReadFrames(buffer); n != buffer.Samples() || err != nil {
				t.Fatalf("ReadFrames ending at %d returned %d, %v", p.frame, n, err)
			}
			var got [3]uint32
			for i := range got {
				got[i] = replay.gus.channels[i].step
			}
			if got != p.steps {
				t.Errorf("frame %d has GF1 steps %v, want %v", p.frame, got, p.steps)
			}
			last = p.frame
		}
	}
	read(point{
		1,
		[3]uint32{220, 0, 220},
	}, point{
		5900,
		[3]uint32{220, 247, 247},
	},
		point{
			11800,
			[3]uint32{247, 247, 247},
		})
	if _, err := player.SeekTime(0); err != nil {
		t.Fatal(err)
	}
	read(point{
		1,
		[3]uint32{220, 0, 220},
	})
}

func TestRenaissanceDelayedInstrumentUsesPreviousNoteAtNewFinetune(t *testing.T) {
	samples := audio.Buffer[float64]{make([]float64, 8192)}
	song := &Module{
		Channels: 1,
		Rows:     trackRows,
		Orders:   []uint8{0},
		Patterns: []Pattern{{1}},
		Tracks: []Track{{{
			Note:   24,
			Sample: 1,
		}, {
			Sample: 2,
			Effect: 14,
			Param:  0xd2,
		}}},
		Samples: []Sample{{
			Volume: 60,
			PCM:    samples,
		}, {
			Volume:   60,
			PCM:      samples,
			FineTune: 5,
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
	for _, probe := range []struct {
		frames int
		step   uint32
	}{
		{
			7400,
			220,
		}, // ED2 restarted with the preceding frequency.
		{
			1000,
			229,
		}, // The next effect tick writes the retuned C.
	} {
		buffer := audio.Buffer[float32]{make([]float32, probe.frames)}
		if n, err := player.ReadFrames(buffer); n != probe.frames || err != nil {
			t.Fatalf("ReadFrames returned %d, %v", n, err)
		}
		if got := replay.gus.channels[0].step; got != probe.step {
			t.Errorf("GF1 step = %d, want %d", got, probe.step)
		}
	}
}
