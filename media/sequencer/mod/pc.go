package mod

import (
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

const (
	pcSampleRate = 8287
	pcPeriodUnit = 4
	pcMinPeriod  = 14 * pcPeriodUnit
	pcMaxPeriod  = 3424 * pcPeriodUnit
)

type pcReplay struct {
	song       *Module
	channels   []pcChannel
	loops      [slots]*synth.SampleLoop
	speed, bpm uint8

	pan7Bit bool
}

type pcChannel struct {
	sample, pending, offset, volumeSlide uint8
	fineTune                             int8
	note, period, target, porta          int
	volume, pan                          int
	vibrato, tremolo                     modulation
	loopRow, loopCount                   int
	glissando, surround                  bool
}

func newPCReplay[T audio.Sample](m *Module) (*Replay[T], sequencer.ReplayConfig[T], error) {
	count := m.ChannelCount()
	config := sequencer.ReplayConfig[T]{
		Channels:        count,
		VoiceLimit:      count,
		StopAtOrderLoop: true,
		MixGain:         float64(min(max(32, 256/count), 128)) / 128,
		InitialTiming: sequencer.TickTiming{
			SecondsPerTick: 2.5 / 125,
			TicksPerRow:    6,
			TruncateFrames: true,
		},
		OrderRows:   make([]int, m.SongLength),
		Instruments: make(map[sequencer.InstrumentID]synth.Instrument[T]),
	}
	for i, pattern := range m.Orders[:m.SongLength] {
		if _, ok := m.PatternCell(int(pattern), rows-1, count-1); !ok {
			return nil, config, fmt.Errorf("MOD order points to missing pattern %d", pattern)
		}
		config.OrderRows[i] = rows
	}
	r := &pcReplay{song: m, channels: make([]pcChannel, count), pan7Bit: uses7BitPanning(m)}
	for i, sample := range m.Samples {
		n := int64(sample.PCM.Frames())
		if n == 0 {
			continue
		}
		if sample.PCM.Channels() != 1 {
			return nil, config, fmt.Errorf("MOD sample %d must be mono", i+1)
		}
		if sample.LoopLength > 2 {
			loop, err := module.Loop(sample.LoopStart, sample.LoopStart+sample.LoopLength, n, false)
			if err != nil {
				return nil, config, fmt.Errorf("MOD sample %d: %w", i+1, err)
			}
			r.loops[i] = loop
		}
		instrument, err := synth.NewPCMInstrument[T](synth.PCMInstrumentConfig[float64]{
			Samples: sample.PCM,
			Format: audio.Format{
				RateHz:   pcSampleRate,
				Layout:   audio.Layout{audio.Mono},
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
			},
			RootHz:           440,
			Loop:             r.loops[i],
			DeclickSampleEnd: true,
		})
		if err != nil {
			return nil, config, fmt.Errorf("MOD sample %d: %w", i+1, err)
		}
		config.Instruments[sequencer.InstrumentID(i+1)] = instrument
	}
	return &Replay[T]{module: m, pc: r}, config, nil
}

func (r *pcReplay) reset() {
	r.speed, r.bpm = 6, 125
	for ch := range r.channels {
		pan := 64
		if ch%4 == 1 || ch%4 == 2 {
			pan = 192
		}
		r.channels[ch] = pcChannel{pan: pan}
	}
}

func (r *pcReplay) stepTick(ctx *sequencer.TickContext) error {
	pos := ctx.Position()
	pattern := int(r.song.Orders[pos.Order])
	first := pos.Tick == 0 && ctx.RowRepeat() == 0
	var flow rowCommands
	for index := range r.channels {
		ch := sequencer.ChannelID(index)
		cell, _ := r.song.PatternCell(pattern, pos.Row, index)
		state := &r.channels[index]
		var err error
		if first {
			err = r.row(ctx, ch, state, cell, &flow)
		} else {
			err = r.effects(ctx, ch, state, cell)
		}
		if err != nil {
			return fmt.Errorf("MOD pattern %d row %d channel %d: %w", pattern, pos.Row, index, err)
		}
	}
	if !first {
		return nil
	}
	if err := ctx.SetTickFrames(max(1, 5*int64(ctx.RateHz())/(2*int64(r.bpm)))); err != nil {
		return err
	}
	return r.advance(ctx, flow)
}

func (r *pcReplay) advance(ctx *sequencer.TickContext, flow rowCommands) error {
	if err := ctx.RepeatRow(flow.delay); err != nil {
		return err
	}
	if flow.loop && !flow.jump && !flow.breakPattern {
		return ctx.LoopRow(flow.row)
	}
	pos := ctx.Position()
	if !flow.jump && !flow.breakPattern && pos.Row != rows-1 {
		return nil
	}
	nextOrder := pos.Order + 1
	if flow.jump {
		nextOrder = flow.order
	}
	if nextOrder >= int(r.song.SongLength) {
		nextOrder, flow.row = 0, 0
		if r.song.Restart < r.song.SongLength {
			nextOrder = int(r.song.Restart)
		}
		flow.jump = true
	}
	for i := range r.channels {
		r.channels[i].loopCount, r.channels[i].loopRow = 0, 0
	}
	if flow.jump {
		if err := ctx.JumpOrder(nextOrder); err != nil {
			return err
		}
	}
	if flow.breakPattern || flow.jump {
		return ctx.BreakPattern(flow.row)
	}
	return nil
}

func uses7BitPanning(m *Module) bool {
	var low, middle, high bool
	for pattern := range m.Patterns {
		for row := range rows {
			for channel := range m.ChannelCount() {
				cell, _ := m.PatternCell(pattern, row, channel)
				if cell.Effect == 8 {
					low = low || cell.Param < 0x80
					middle = middle || cell.Param >= 0x30
					high = high || cell.Param > 0x8f && cell.Param != 0xa4
				}
				if cell.Effect == 0xe && cell.Param>>4 == 8 {
					middle = middle || cell.Param&15 >= 3
				}
			}
		}
	}
	return low && middle && !high
}

func pcNote(period int, fineTune int8) int {
	for note := range 96 {
		pitch := pcPeriod(note, fineTune)
		if pitch <= period {
			if note != 0 && pcPeriod(note-1, fineTune)-period < period-pitch {
				return note - 1
			}
			return note
		}
	}
	return 95
}

func pcPeriod(note int, fineTune int8) int {
	if fineTune != 0 {
		return (periods[fineTune&15][note%12] << 4) >> (note / 12)
	}
	switch {
	case note == 23:
		return 907 * pcPeriodUnit
	case note < 24:
		return (periods[0][note%12] << 4) >> (note / 12)
	case note < 60:
		return periods[0][note-24] * pcPeriodUnit
	default:
		// The on-disk note table rounds to whole periods in each octave.
		return (periods[0][24+note%12] >> (note/12 - 4)) * pcPeriodUnit
	}
}

func pcSourceHz(period int) float64 {
	return float64(int(paulaClock)*pcPeriodUnit*16/min(max(period, pcMinPeriod), pcMaxPeriod)) / 16
}

func (s *pcChannel) balance(volume int) (pan, gain float64) {
	right := float64(s.pan) / 256
	left := 1 - right
	loudest := max(left, right)
	return (right - left) / loudest, loudest * float64(volume) / 64
}

func (r *pcReplay) trigger(ctx *sequencer.TickContext, ch sequencer.ChannelID, s *pcChannel, offset int64) error {
	if s.sample == 0 || s.period == 0 {
		return nil
	}
	index := s.sample - 1
	length := int64(r.song.Samples[index].PCM.Frames())
	if loop := r.loops[index]; loop != nil && offset >= loop.EndFrame {
		offset = loop.StartFrame + (offset-loop.StartFrame)%(loop.EndFrame-loop.StartFrame)
	}
	if offset >= length {
		return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
	}
	pan, gain := s.balance(s.volume)
	if err := module.TriggerAtOffset(ctx, ch, sequencer.InstrumentID(s.sample), pcSourceHz(s.period), gain, pan, offset); err != nil {
		return err
	}
	return s.updateSurround(ctx, ch)
}

func (s *pcChannel) update(ctx *sequencer.TickContext, ch sequencer.ChannelID, period, volume int) error {
	if _, ok := ctx.ForegroundVoice(ch); !ok {
		return nil
	}
	if period > 0 {
		if err := module.SetSourceRate(ctx, ch, pcSourceHz(period)); err != nil {
			return err
		}
	}
	pan, gain := s.balance(volume)
	if err := module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), gain)); err != nil {
		return err
	}
	if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), pan)); err != nil {
		return err
	}
	return s.updateSurround(ctx, ch)
}

func (s *pcChannel) updateSurround(ctx *sequencer.TickContext, ch sequencer.ChannelID) error {
	return module.Emit(ctx, ch, synth.VoiceEvent{Frame: ctx.Frame(), Control: synth.PCMSurround{Enabled: s.surround}})
}
