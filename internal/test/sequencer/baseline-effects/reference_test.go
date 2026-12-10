package main

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
	"github.com/BeatGlow/audio/media/sequencer/mod"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
	"github.com/BeatGlow/audio/media/sequencer/xm"
	"github.com/BeatGlow/audio/synth"
)

type observedControl struct {
	position   sequencer.Position
	instrument sequencer.InstrumentID
	control    synth.Control
}

type observedReplay struct {
	modRegisters map[sequencer.Position][4]mod.ChannelState
	sequencer.Replay
	position sequencer.Position
	timeline []tickStart
	starts   map[sequencer.Position]int64
	controls []observedControl
}

func (r *observedReplay) StepTick(ctx *sequencer.TickContext) error {
	r.position = ctx.Position()
	r.starts[r.position] = ctx.Frame()
	r.timeline = append(r.timeline, tickStart{
		r.position,
		ctx.Frame(),
	})
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	if replay, ok := r.Replay.(*mod.Replay[float32]); ok {
		if r.modRegisters == nil {
			r.modRegisters = make(map[sequencer.Position][4]mod.ChannelState)
		}
		r.modRegisters[r.position] = replay.OutputChannelStates()
	}
	return nil
}

type observedInstrument struct {
	synth.Instrument[float32]
	id     sequencer.InstrumentID
	replay *observedReplay
}

func (i observedInstrument) NewVoice(format audio.Format) (synth.Voice[float32], error) {
	voice, err := i.Instrument.NewVoice(format)
	if err != nil {
		return nil, err
	}
	return observedVoice{
		Voice:      voice,
		instrument: i,
	}, nil
}

type observedVoice struct {
	synth.Voice[float32]
	instrument observedInstrument
}

func (v observedVoice) ScheduleTick(first, end int64) error {
	if voice, ok := v.Voice.(synth.TickVoice[float32]); ok {
		return voice.ScheduleTick(first, end)
	}
	return nil
}

func (v observedVoice) Schedule(event synth.VoiceEvent) error {
	if err := v.Voice.Schedule(event); err != nil {
		return err
	}
	i := v.instrument
	i.replay.controls = append(i.replay.controls, observedControl{
		i.replay.position,
		i.id,
		event.Control,
	})
	return nil
}

func observeModule[M, O any, R sequencer.Replay](
	t *testing.T, file string, parse func([]byte) (*M, error),
	replay func(*M, ...O) (R, sequencer.ReplayConfig[float32], error), rate, frames int,
) *observedReplay {
	t.Helper()
	fileData, err := songs.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	module, err := parse(fileData)
	if err != nil {
		t.Fatal(err)
	}
	native, config, err := replay(module)
	if err != nil {
		t.Fatal(err)
	}
	return observeReplay(t, native, config, rate, frames)
}

func observeReplay(t *testing.T, native sequencer.Replay, config sequencer.ReplayConfig[float32], rate, frames int) *observedReplay {
	t.Helper()
	probe := &observedReplay{
		Replay: native,
		starts: make(map[sequencer.Position]int64),
	}
	for id, instrument := range config.Instruments {
		config.Instruments[id] = observedInstrument{
			instrument,
			id,
			probe,
		}
	}
	format := audio.Format{
		RateHz: rate,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	player, err := sequencer.NewReplayPlayer(format, probe, config)
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[float32]{make([]float32, 256), make([]float32, 256)}
	for remaining := frames; remaining > 0; {
		count := min(remaining, 256)
		got, err := player.ReadFrames(audio.Buffer[float32]{block[0][:count], block[1][:count]})
		if got != count || err != nil {
			t.Fatalf("rendered %d/%d input frames before %v", got, count, err)
		}
		remaining -= got
	}
	return probe
}

func TestIndependentArchiveEffectLandmarks(t *testing.T) {
	const rate = 48000
	t.Run("MOD later-tick period slide", func(t *testing.T) {
		probe := observeModule(t, "k0w-rsnd.mod", mod.Parse, newSoftwareMOD, rate, rate*16)
		requirePeriods(t, probe, sequencer.Position{
			Order: 1,
			Row:   63,
		}, 4, 3546895,
			[]int{214 * 4096, 218 * 4096, 222 * 4096, 226 * 4096, 230 * 4096})
	})
	t.Run("XM sample offset", func(t *testing.T) {
		probe := observeModule(t, "tgm-tiny_fm.xm", xm.Parse, xm.NewReplay[float32], rate, rate*3)
		pos := sequencer.Position{Row: 22}
		for _, event := range probe.controls {
			if trigger, ok := event.control.(synth.Trigger); event.position == pos && ok && trigger.OffsetSourceFrame == 512 {
				// libxmp reports source frame 512 at tick zero. The
				// track's next tick must leave the active cursor alone.
				for _, following := range probe.controls {
					if following.position == (sequencer.Position{
						Row:  22,
						Tick: 1,
					}) && following.instrument == event.instrument {
						if _, retrigger := following.control.(synth.Trigger); retrigger {
							t.Fatal("XM offset retriggered on tick one")
						}
					}
				}
				return
			}
		}
		t.Fatal("missing the archive XM note at the reference sample offset")
	})
	t.Run("S3M upward slide and event frame", func(t *testing.T) {
		probe := observeModule(t, "rm-hip_-_ohne_titel.s3m", s3m.Parse, s3m.NewReplay[float32], rate, rate*11)
		pos := sequencer.Position{
			Order: 1,
			Row:   60,
		}
		if probe.starts[pos] != 476160 {
			t.Fatalf("S3M slide starts at %d frames, reference 476160", probe.starts[pos])
		}
		requirePeriods(t, probe, pos, 4, 428*8363, []int{1299771, 1238328, 1176892, 1115450})
	})
	t.Run("IT pattern break and downward slide", func(t *testing.T) {
		probe := observeModule(t, "dmcjingl.it", it.Parse, it.NewReplay[float32], rate, rate*26)
		if pos := (sequencer.Position{Order: 1}); probe.starts[pos] != 138240 {
			t.Errorf("IT next pattern starts at %d frames, reference 138240", probe.starts[pos])
		}
		pos := sequencer.Position{
			Order: 2,
			Row:   60,
		}
		if probe.starts[pos] != 1209600 {
			t.Fatalf("IT slide starts at %d frames, reference 1209600", probe.starts[pos])
		}
		requirePeriods(t, probe, pos, 8, 428*8363,
			[]int{1753088, 1810983, 1870791, 1932573, 1996396})
	})
}

// libxmp reports periods in 1/4096 units. Its integer note calibration and
// mixer bend table can differ slightly from the source-rate calculation.
func requirePeriods(t *testing.T, trace *observedReplay, pos sequencer.Position, instrument sequencer.InstrumentID, clock float64, period []int) {
	t.Helper()
	// Tick zero is covered by the scheduled note or previous row. Each
	// subsequent tick must change pitch without replacing the voice.
	for tick := 1; tick < len(period); tick++ {
		pos.Tick = tick
		target := clock * 4096 / float64(period[tick])
		var hz float64
		for _, record := range trace.controls {
			if record.position != pos || record.instrument != instrument {
				continue
			}
			switch control := record.control.(type) {
			case synth.Trigger:
				t.Fatalf("%+v: pitch slide restarted sample %d", pos, instrument)
			case synth.SetPitch:
				hz = control.Pitch.Value * 48000
			}
		}
		if math.Abs(hz/target-1) > .012 {
			t.Errorf("%+v: sample %d source rate %.2f Hz, reference %.2f Hz", pos, instrument, hz, target)
		}
	}
}
