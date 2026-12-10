package sequencer_test

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

var (
	_ audio.Source[float64] = (*sequencer.Player[float64])(nil)
	_ audio.FrameSeeker     = (*sequencer.Player[float64])(nil)
	_ audio.BlockSizeHint   = (*sequencer.Player[float64])(nil)
)

func TestSequencerSeekPreservesPCMAndReplayState(t *testing.T) {
	format := sequencerFormat(12000)
	data := make([]float64, 16)
	for i := range data {
		data[i] = float64(i-7) / 16
	}
	clip, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
		Samples: audio.Buffer[float64]{data},
		Format:  format,
		RootHz:  440,
		Loop: &synth.SampleLoop{
			StartFrame: 6,
			EndFrame:   16,
		},
		Envelope: synth.ADSR{
			Attack:  time.Millisecond,
			Sustain: 1,
			Release: 5 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var resets int
	replay := replayFuncs{
		reset: func() error { resets++; return nil },
		step: func(ctx *sequencer.TickContext) error {
			switch ctx.Position() {
			case (sequencer.Position{}):
				_, err := ctx.StartVoice(0, 1, synth.Trigger{
					Pitch: synth.Pitch{
						Kind:  synth.PitchSampleStep,
						Value: .5,
					},
					Gain:              .6,
					OffsetSourceFrame: 2,
				}, sequencer.CutPrior)
				return err
			case (sequencer.Position{Tick: 1}):
				if err := ctx.SetTickDuration(.002); err != nil {
					return err
				}
				if voice, ok := ctx.ForegroundVoice(0); ok {
					return ctx.Emit(
						voice,
						synth.SetPitchAt(ctx.Frame(), synth.Pitch{
							Kind:  synth.PitchSampleStep,
							Value: 1.125,
						}),
					)
				}
			case (sequencer.Position{Row: 1}):
				if voice, ok := ctx.ForegroundVoice(0); ok {
					return ctx.Emit(voice, synth.ReleaseAt(ctx.Frame()))
				}
			}
			return nil
		},
	}
	player, err := sequencer.NewReplayPlayer(format, replay, sequencer.ReplayConfig[float64]{
		Channels:    1,
		OrderRows:   []int{2},
		VoiceLimit:  1,
		RepeatCount: 1,
		Instruments: map[sequencer.InstrumentID]synth.Instrument[float64]{1: clip},
		InitialTiming: sequencer.TickTiming{
			SecondsPerTick: .001,
			TicksPerRow:    2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if size := player.PreferredBlockFrames(); size != 256 {
		t.Fatalf("mix block hint = %d frames", size)
	}

	baseline := make([]float64, 168)
	if n, err := player.ReadFrames(audio.Buffer[float64]{baseline}); n != len(baseline) || err != io.EOF {
		t.Fatalf("sequential reference read %d frames, %v", n, err)
	}
	if err := player.Restart(); err != nil {
		t.Fatal(err)
	}
	initialResets := resets

	check := func(target, actual time.Duration, offset int, want sequencer.Position, resetsAfter int) {
		t.Helper()
		at, err := player.SeekTime(target)
		if err != nil || at != actual || player.Position() != want || resets != resetsAfter {
			t.Fatalf("seek %s = %s, %v, position %+v and %d resets", target, at, err, player.Position(), resets)
		}
		got := make([]float64, 6)
		if n, err := player.ReadFrames(audio.Buffer[float64]{got}); n != len(got) || err != nil ||
			!slices.Equal(got, baseline[offset:offset+len(got)]) {
			t.Fatalf(
				"PCM after seeking to frame %d: %v, want %v (%d frames, %v)",
				offset,
				got,
				baseline[offset:offset+len(got)],
				n,
				err,
			)
		}
	}

	check(1450*time.Microsecond, 1416667*time.Nanosecond, 17, sequencer.Position{Tick: 1}, initialResets)
	check(4*time.Millisecond, 4*time.Millisecond, 48, sequencer.Position{Row: 1}, initialResets)
	// Forward seek into the second pass crosses exactly one replay reset.
	check(8*time.Millisecond, 8*time.Millisecond, 96, sequencer.Position{Tick: 1}, initialResets+1)
	// Backward seek into the first pass needs one reset before rendering.
	check(2*time.Millisecond, 2*time.Millisecond, 24, sequencer.Position{Tick: 1}, initialResets+2)
	// The last six-frame read left the source at frame 30.
	before := resets
	if got, err := player.SeekTime(2500 * time.Microsecond); err != nil || got != 2500*time.Microsecond || resets != before {
		t.Fatalf("seek to current frame = %s, %v with %d resets", got, err, resets)
	}
	if _, err := player.SeekTime(-time.Nanosecond); err == nil || player.Position() != (sequencer.Position{Tick: 1}) {
		t.Fatalf("invalid seek changed playhead to %+v or returned %v", player.Position(), err)
	}
	if got, err := player.SeekTime(14 * time.Millisecond); err != nil || got != 14*time.Millisecond {
		t.Fatalf("seek to end = %s, %v", got, err)
	}
	if got, err := player.SeekTime(time.Second); !errors.Is(err, io.EOF) || got != 14*time.Millisecond {
		t.Fatalf("seek beyond end = %s, %v", got, err)
	}
	if n, err := player.ReadFrames(audio.Buffer[float64]{{0}}); n != 0 || err != io.EOF {
		t.Fatalf("read at end returned %d frames, %v", n, err)
	}
	check(0, 0, 0, sequencer.Position{}, initialResets+4)
}

func TestEmptySequencerSeek(t *testing.T) {
	player, err := sequencer.NewReplayPlayer(sequencerFormat(12000), replayFuncs{
		reset: func() error { return nil },
		step:  func(*sequencer.TickContext) error { return errors.New("empty replay ran a tick") },
	}, sequencer.ReplayConfig[float64]{
		Channels:   1,
		VoiceLimit: 1,
		InitialTiming: sequencer.TickTiming{
			SecondsPerTick: .001,
			TicksPerRow:    1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if at, err := player.SeekTime(0); at != 0 || err != nil {
		t.Fatalf("seek to empty song start = %s, %v", at, err)
	}
	if at, err := player.SeekTime(time.Second); at != 0 || err != io.EOF {
		t.Fatalf("seek beyond empty song = %s, %v", at, err)
	}
}
