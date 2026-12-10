package sequencer_test

import (
	"errors"
	"io"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

type replayFuncs struct {
	reset func() error
	step  func(*sequencer.TickContext) error
}

func (r replayFuncs) Reset() error                              { return r.reset() }
func (r replayFuncs) StepTick(ctx *sequencer.TickContext) error { return r.step(ctx) }

type tickTrace struct {
	position sequencer.Position
	frame    int64
}

func TestSequencerClockFlowAndRepeatAreIndependentOfReadSize(t *testing.T) {
	format := sequencerFormat(8)
	rows := []int{3, 3, 3}
	clip := constantInstrument(t, .5, nil)
	var baseline []float64
	wantFrames := []int64{0, 2, 4, 7, 8, 10, 11, 12, 15, 17, 19, 20}
	path := []sequencer.Position{
		{
			Order: 0,
			Row:   0,
			Tick:  0,
		}, {
			Order: 0,
			Row:   0,
			Tick:  1,
		}, {
			Order: 0,
			Row:   0,
			Tick:  2,
		},
		{
			Order: 2,
			Row:   1,
		}, {
			Order: 2,
			Row:   1,
		}, {
			Order: 2,
			Row:   2,
		},
	}
	for _, size := range []int{1, 7, 64} {
		var trace []tickTrace
		var resetCount, visits int
		replay := replayFuncs{
			reset: func() error { resetCount++; visits = 0; return nil },
			step: func(ctx *sequencer.TickContext) error {
				pos := ctx.Position()
				trace = append(trace, tickTrace{
					position: pos,
					frame:    ctx.Frame(),
				})
				switch pos {
				case path[0]:
					_, err := ctx.StartVoice(0, 1, testTrigger(1), sequencer.CutPrior)
					return err
				case path[1]:
					requireRequest(t, ctx.SetTickDuration(.3125))
					requireRequest(t, ctx.SetSpeed(3))
					requireRequest(t, ctx.JumpOrder(1))
					requireRequest(t, ctx.BreakPattern(0))
					requireRequest(t, ctx.LoopRow(1))
				case path[2]:
					requireRequest(t, ctx.JumpOrder(2))
					requireRequest(t, ctx.BreakPattern(1))
				case path[3]:
					visits++
					requireRequest(t, ctx.SetTickDuration(.1875))
					requireRequest(t, ctx.SetSpeed(1))
					if visits == 1 {
						requireRequest(t, ctx.LoopRow(1))
					}
				case path[5]:
					requireRequest(t, ctx.SetTickDuration(.15625))
					requireRequest(t, ctx.JumpOrder(99))
					ctx.EndSong()
				default:
					t.Fatalf("unexpected tick %+v", pos)
				}
				return nil
			},
		}
		bank := map[sequencer.InstrumentID]synth.Instrument[float64]{1: clip}
		player, err := sequencer.NewReplayPlayer(format, replay, sequencer.ReplayConfig[float64]{
			Channels:    1,
			OrderRows:   rows,
			Instruments: bank,
			VoiceLimit:  1,
			RepeatCount: 1,
			InitialTiming: sequencer.TickTiming{
				SecondsPerTick: .1875,
				TicksPerRow:    2,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		rows[2] = 1
		delete(bank, 1)
		got := renderSequencer(t, player, size)
		rows[2] = 3
		if len(got) != 22 || !slices.Equal(got, slices.Repeat([]float64{.5}, 22)) || resetCount != 2 {
			t.Fatalf("size %d: read %v, resets %d", size, got, resetCount)
		}
		if player.Position() != path[5] {
			t.Fatalf("EOF position = %+v", player.Position())
		}
		if len(trace) != len(wantFrames) {
			t.Fatalf("size %d: trace = %v", size, trace)
		}
		for i, tick := range trace {
			if tick.frame != wantFrames[i] || tick.position != path[i%len(path)] {
				t.Fatalf("size %d: tick %d = %+v, want %+v at %d", size, i, tick, path[i%len(path)], wantFrames[i])
			}
		}
		if baseline != nil && !slices.Equal(got, baseline) {
			t.Fatalf("size %d: PCM does not match the baseline", size)
		}
		baseline = got
		before := slices.Clone(trace)
		trace = nil
		requireRequest(t, player.Restart())
		if player.Position() != (sequencer.Position{}) || !slices.Equal(renderSequencer(t, player, size), baseline) ||
			!slices.Equal(trace, before) || resetCount != 4 {
			t.Fatalf("size %d: restart changed position, PCM, trace or reset count", size)
		}
	}
}

func TestSequencerDetachesVoicesAndAdvancesTheirTickEnvelopes(t *testing.T) {
	release, err := synth.NewADSR(0, 0, 1, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	point := synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: .5,
		}, {
			Tick:  1,
			Value: .25,
		}},
	}
	bank := map[sequencer.InstrumentID]synth.Instrument[float64]{
		1: constantInstrument(t, .5, release),
		2: constantInstrument(t, .5, point),
		3: constantInstrument(t, .5, nil),
	}
	want := []float64{.5, .5, .625, .5, .4375, .3125, .25, .25}
	for _, size := range []int{1, 3, 8} {
		var a, b, c sequencer.VoiceID
		replay := replayFuncs{
			reset: func() error { return nil },
			step: func(ctx *sequencer.TickContext) error {
				switch ctx.Position().Row {
				case 0:
					a = startTestVoice(t, ctx, 1, 1, sequencer.CutPrior)
				case 1:
					b = startTestVoice(t, ctx, 2, 1, sequencer.ReleasePrior)
					scoped, err := ctx.WithChannel(0)
					requireRequest(t, err)
					if _, ok := ctx.Channel(); ok {
						t.Fatal("unscoped context reports a channel")
					}
					var effect sequencer.Effect = gainEffect(.5)
					requireRequest(t, effect.Apply(&scoped))
				case 2:
					c = startTestVoice(t, ctx, 3, .25, sequencer.KeepPrior)
				case 3:
					if err := ctx.Emit(a, synth.SetGainAt(ctx.Frame(), 1)); err == nil {
						t.Fatal("released voice remained addressable past its tail")
					}
					requireRequest(t, ctx.Emit(b, synth.CutAt(ctx.Frame())))
					d := startTestVoice(t, ctx, 3, .5, sequencer.CutPrior)
					if d == a || d == b || d == c {
						t.Fatal("retired voice ID reused")
					}
					if err := ctx.Emit(c, synth.ReleaseAt(ctx.Frame())); err == nil {
						t.Fatal("cut voice remained addressable")
					}
				}
				return nil
			},
		}
		player, err := sequencer.NewReplayPlayer(sequencerFormat(8), replay, sequencer.ReplayConfig[float64]{
			Channels:    1,
			OrderRows:   []int{4},
			Instruments: bank,
			VoiceLimit:  3,
			InitialTiming: sequencer.TickTiming{
				SecondsPerTick: .25,
				TicksPerRow:    1,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := renderSequencer(t, player, size); !slices.Equal(got, want) {
			t.Fatalf("size %d: PCM %v, want %v", size, got, want)
		}
	}
}

func TestSequencerFailedReplacementKeepsForegroundAtVoiceLimit(t *testing.T) {
	var first, second sequencer.VoiceID
	var previous sequencer.TickContext
	replay := replayFuncs{
		reset: func() error { return nil },
		step: func(ctx *sequencer.TickContext) error {
			if ctx.Position().Row == 0 {
				first = startTestVoice(t, ctx, 1, 1, sequencer.CutPrior)
				previous = *ctx
				return nil
			}
			if err := previous.SetSpeed(5); err == nil {
				t.Fatal("saved tick context could modify a later tick")
			}
			if _, err := ctx.StartVoice(0, 1, testTrigger(1), sequencer.KeepPrior); err == nil {
				t.Fatal("kept a voice beyond the pool bound")
			}
			invalid := testTrigger(1)
			invalid.OffsetSourceFrame = 1
			if _, err := ctx.StartVoice(0, 1, invalid, sequencer.CutPrior); err == nil {
				t.Fatal("accepted invalid replacement trigger")
			}
			if id, ok := ctx.ForegroundVoice(0); !ok || id != first {
				t.Fatal("failed replacement changed foreground")
			}
			if err := ctx.Emit(first, synth.SetGainAt(ctx.Frame()+1, 0)); err == nil {
				t.Fatal("accepted a control for a later frame")
			}
			second = startTestVoice(t, ctx, 1, .5, sequencer.CutPrior)
			if second == first {
				t.Fatal("replacement reused voice ID")
			}
			return nil
		},
	}
	player, err := sequencer.NewReplayPlayer(sequencerFormat(8), replay, sequencer.ReplayConfig[float64]{
		Channels:    1,
		OrderRows:   []int{2},
		VoiceLimit:  1,
		Instruments: map[sequencer.InstrumentID]synth.Instrument[float64]{1: constantInstrument(t, .5, nil)},
		InitialTiming: sequencer.TickTiming{
			SecondsPerTick: .125,
			TicksPerRow:    1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := renderSequencer(t, player, 9); !slices.Equal(got, []float64{.5, .25}) {
		t.Fatalf("replacement PCM = %v", got)
	}
}

func TestSequencerNativeSampleStepUsesTheOutputRate(t *testing.T) {
	clip := make([]float64, 4096)
	for i := range clip {
		clip[i] = float64(i) / 4096
	}
	instrument, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
		Samples: audio.Buffer[float64]{clip},
		Format:  sequencerFormat(12000),
		RootHz:  440,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		replay := replayFuncs{
			reset: func() error { return nil },
			step: func(ctx *sequencer.TickContext) error {
				if ctx.RateHz() != rate {
					t.Fatalf("RateHz = %d, want %d", ctx.RateHz(), rate)
				}
				if ctx.Position().Row == 1 {
					return ctx.SetTickDuration(1.25 / float64(rate))
				}
				trigger := synth.Trigger{
					Pitch: synth.Pitch{
						Kind:  synth.PitchSampleStep,
						Value: 24000 / float64(ctx.RateHz()),
					},
					Gain: 1,
				}
				_, err := ctx.StartVoice(0, 1, trigger, sequencer.CutPrior)
				return err
			},
		}
		player, err := sequencer.NewReplayPlayer(sequencerFormat(rate), replay, sequencer.ReplayConfig[float64]{
			Channels:    1,
			OrderRows:   []int{2},
			VoiceLimit:  1,
			Instruments: map[sequencer.InstrumentID]synth.Instrument[float64]{1: instrument},
			InitialTiming: sequencer.TickTiming{
				SecondsPerTick: .1,
				TicksPerRow:    1,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := renderSequencer(t, player, 127)
		if len(got) != rate/10+1 || math.Abs(got[len(got)-1]-2400.0/4096) > 1e-11 {
			t.Fatalf(
				"rate %d: %d frames, last sample %g; want %d frames and source frame 2400",
				rate,
				len(got),
				got[len(got)-1],
				rate/10+1,
			)
		}
	}
}

type gainEffect float64

func (effect gainEffect) Apply(ctx *sequencer.TickContext) error {
	channel, ok := ctx.Channel()
	if !ok {
		return errors.New("missing channel scope")
	}
	id, ok := ctx.ForegroundVoice(channel)
	if !ok {
		return errors.New("missing foreground voice")
	}
	return ctx.Emit(id, synth.SetGainAt(ctx.Frame(), float64(effect)))
}

func sequencerFormat(rate int) audio.Format {
	return audio.Format{
		RateHz: rate,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
}

func constantInstrument(t *testing.T, level float64, envelope synth.Envelope) synth.Instrument[float64] {
	t.Helper()
	clip, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
		Samples:  audio.Buffer[float64]{{level}},
		Format:   sequencerFormat(8),
		RootHz:   2,
		Envelope: envelope,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return clip
}

func testTrigger(gain float64) synth.Trigger {
	return synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 2,
		},
		Gain: gain,
	}
}

func startTestVoice(t *testing.T, ctx *sequencer.TickContext, id sequencer.InstrumentID, gain float64, prior sequencer.PriorVoice) sequencer.VoiceID {
	t.Helper()
	voice, err := ctx.StartVoice(0, id, testTrigger(gain), prior)
	if err != nil {
		t.Fatal(err)
	}
	if foreground, ok := ctx.ForegroundVoice(0); !ok || foreground != voice {
		t.Fatal("new voice was not assigned to its channel")
	}
	return voice
}

func requireRequest(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func renderSequencer(t *testing.T, player *sequencer.Player[float64], size int) []float64 {
	t.Helper()
	var result []float64
	block := make([]float64, size)
	for len(result) < 10000 {
		n, err := player.ReadFrames(audio.Buffer[float64]{block})
		result = append(result, block[:n]...)
		if errors.Is(err, io.EOF) {
			if n == 0 && len(result) > 0 {
				t.Fatal("EOF did not accompany final PCM")
			}
			if final, err := player.ReadFrames(audio.Buffer[float64]{block}); final != 0 || !errors.Is(err, io.EOF) {
				t.Fatalf("read after EOF: %d frames, %v", final, err)
			}
			return result
		}
		if err != nil || n == 0 {
			t.Fatalf("sequencer read %d with %v", n, err)
		}
	}
	t.Fatal("replay did not finish within the fixture frame budget")
	return nil
}

func TestSequencerValidatesOnlyTheSelectedFlowTargetAtRowEnd(t *testing.T) {
	for _, tc := range []struct {
		name     string
		request  func(*sequencer.TickContext) error
		endError bool
	}{
		{
			name: "break on the final order ends the pass",
			request: func(ctx *sequencer.TickContext) error {
				return ctx.BreakPattern(10)
			},
		},
		{
			name:     "invalid selected entry row",
			endError: true,
			request: func(ctx *sequencer.TickContext) error {
				if err := ctx.JumpOrder(0); err != nil {
					return err
				}
				return ctx.BreakPattern(3)
			},
		},
		{
			name: "earlier invalid target is superseded",
			request: func(ctx *sequencer.TickContext) error {
				if err := ctx.JumpOrder(10); err != nil {
					return err
				}
				ctx.EndSong()
				return nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			player, err := sequencer.NewReplayPlayer(sequencerFormat(8), replayFuncs{
				reset: func() error { return nil },
				step: func(ctx *sequencer.TickContext) error {
					for _, seconds := range []float64{0, .1, math.Inf(1), math.NaN(), 0x1p30} {
						if err := ctx.SetTickDuration(seconds); err == nil {
							t.Fatalf("accepted invalid tick duration %g", seconds)
						}
					}
					if err := ctx.SetSpeed(0); err == nil {
						t.Fatal("accepted zero speed")
					}
					return tc.request(ctx)
				},
			}, sequencer.ReplayConfig[float64]{
				Channels:   1,
				OrderRows:  []int{1},
				VoiceLimit: 1,
				InitialTiming: sequencer.TickTiming{
					SecondsPerTick: .25,
					TicksPerRow:    1,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			block := audio.Buffer[float64]{make([]float64, 4)}
			n, err := player.ReadFrames(block)
			if n != 2 {
				t.Fatalf("read %d frames, want 2", n)
			}
			if tc.endError {
				if err == nil || errors.Is(err, io.EOF) {
					t.Fatalf("wanted a flow error, got %v", err)
				}
			} else if !errors.Is(err, io.EOF) {
				t.Fatalf("wanted EOF, got %v", err)
			}
		})
	}
}
