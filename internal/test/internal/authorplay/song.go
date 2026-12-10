package authorplay

import (
	"time"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

type event struct {
	note string
	rows int
}

// The folk melody is transposed into D minor. Durations are in eighth-note rows.
var verse = []event{
	{
		"A4",
		2,
	}, {
		"E4",
		1,
	}, {
		"F4",
		1,
	}, {
		"G4",
		2,
	}, {
		"F4",
		1,
	}, {
		"E4",
		1,
	},
	{
		"D4",
		2,
	}, {
		"D4",
		1,
	}, {
		"F4",
		1,
	}, {
		"A4",
		2,
	}, {
		"G4",
		1,
	}, {
		"F4",
		1,
	},
	{
		"E4",
		3,
	}, {
		"F4",
		1,
	}, {
		"G4",
		2,
	}, {
		"A4",
		2,
	},
	{
		"F4",
		2,
	}, {
		"D4",
		2,
	}, {
		"D4",
		3,
	}, {
		"",
		1,
	},
}

var answer = []event{
	{
		"G4",
		3,
	}, {
		"Bb4",
		1,
	}, {
		"D5",
		2,
	}, {
		"C5",
		1,
	}, {
		"Bb4",
		1,
	},
	{
		"A4",
		3,
	}, {
		"F4",
		1,
	}, {
		"A4",
		2,
	}, {
		"G4",
		1,
	}, {
		"F4",
		1,
	},
	{
		"E4",
		2,
	}, {
		"E4",
		1,
	}, {
		"F4",
		1,
	}, {
		"G4",
		2,
	}, {
		"A4",
		2,
	},
	{
		"F4",
		2,
	}, {
		"D4",
		2,
	}, {
		"D4",
		3,
	}, {
		"",
		1,
	},
}

const (
	melodyChannel = iota
	bassChannel
	drumChannel
	ornamentChannel
	overlayChannel
	flowChannel
)

func compose(bank [instrumentCount]synth.Instrument[float32]) (
	*sequencer.Song[float32], [instrumentCount]sequencer.InstrumentID, error,
) {
	var ids [instrumentCount]sequencer.InstrumentID
	initial := sequencer.Timing{
		BPM:         150,
		RowsPerBeat: 2,
		TicksPerRow: 4,
	}
	song, err := sequencer.NewSong[float32](8, initial)
	if err != nil {
		return nil, ids, err
	}
	for i, instrument := range bank {
		ids[i], err = song.AddInstrument(instrument)
		if err != nil {
			return nil, ids, err
		}
	}
	a, err := song.AddPattern(34)
	if err != nil {
		return nil, ids, err
	}
	b, err := song.AddPattern(33)
	if err != nil {
		return nil, ids, err
	}
	if err := song.SetOrder([]sequencer.PatternID{a, b, a}); err != nil {
		return nil, ids, err
	}
	if err := song.SetRowTiming(a, 1, initial); err != nil {
		return nil, ids, err
	}
	if err := song.SetRowTiming(b, 0, sequencer.Timing{
		BPM:         187.5,
		RowsPerBeat: 2,
		TicksPerRow: 4,
	}); err != nil {
		return nil, ids, err
	}
	if err := putLead(song, a, 1, verse, ids, false); err != nil {
		return nil, ids, err
	}
	if err := putLead(song, b, 0, answer, ids, true); err != nil {
		return nil, ids, err
	}

	pickup, err := noteCell("D5", ids[pluck], .20)
	if err != nil {
		return nil, ids, err
	}
	if err := song.SetCell(a, 0, ornamentChannel, pickup); err != nil {
		return nil, ids, err
	}
	dimmer := visitGainSpec{
		first: .60,
		again: .36,
	}
	if err := appendEffects(song, a, 1, melodyChannel, dimmer); err != nil {
		return nil, ids, err
	}
	if err := appendEffects(song, a, 9, melodyChannel, dimmer); err != nil {
		return nil, ids, err
	}
	if err := appendEffects(song, a, 17, melodyChannel, sequencer.Volume{Gain: .50}); err != nil {
		return nil, ids, err
	}
	if err := appendEffects(
		song,
		b,
		0,
		melodyChannel,
		sequencer.NoteDelay{Ticks: 1},
		sequencer.PitchSlide{SemitonesPerTick: .08},
	); err != nil {
		return nil, ids, err
	}

	for _, phrase := range []struct {
		id    sequencer.PatternID
		start int
		drum  sequencer.InstrumentID
	}{
		{
			a,
			1,
			ids[kick808],
		}, {
			b,
			0,
			ids[kick909],
		},
	} {
		for i := 0; i < 32; i += 4 {
			row := phrase.start + i
			name := "D3"
			if i%8 != 0 {
				name = "A2"
			}
			bassCell, err := noteCell(name, ids[bass], .08, panEffect(-.16))
			if err != nil {
				return nil, ids, err
			}
			if err := song.SetCell(phrase.id, row, bassChannel, bassCell); err != nil {
				return nil, ids, err
			}
			if err := appendEffects(song, phrase.id, row+3, bassChannel, fadeEffect(28*time.Millisecond)); err != nil {
				return nil, ids, err
			}
			gain := .32
			if i%8 == 4 {
				gain = .25
			}
			if err := song.SetCell(phrase.id, row, drumChannel, sequencer.Cell{
				Effects: []sequencer.EffectSpec{rawNote{
					id:         phrase.drum,
					gain:       gain,
					sourceRate: clipRate,
					ratio:      1,
					prior:      sequencer.CutPrior,
				}},
			}); err != nil {
				return nil, ids, err
			}
		}
	}

	ornament, err := noteCell("D5", ids[pluck], .135, sequencer.Retrigger{
		Every:         2,
		ResetEnvelope: true,
	})
	if err != nil {
		return nil, ids, err
	}
	if err := song.SetCell(b, 6, ornamentChannel, ornament); err != nil {
		return nil, ids, err
	}
	for i, prior := range []sequencer.PriorVoice{sequencer.CutPrior, sequencer.KeepPrior, sequencer.ReleasePrior} {
		if err := appendEffects(song, b, 8+i, overlayChannel, rawNote{
			id:           ids[sustain],
			gain:         .09,
			sourceRate:   clipRate,
			ratio:        .55,
			offset:       60,
			prior:        prior,
			releasePrior: i == 1,
		}); err != nil {
			return nil, ids, err
		}
	}
	if err := appendEffects(song, b, 11, overlayChannel, fadeEffect(28*time.Millisecond)); err != nil {
		return nil, ids, err
	}
	if err := song.SetCell(b, 12, overlayChannel, sequencer.Cell{Action: sequencer.NoteCut}); err != nil {
		return nil, ids, err
	}
	if err := appendEffects(song, a, 33, bassChannel, sequencer.Volume{Gain: 0}); err != nil {
		return nil, ids, err
	}
	if err := appendEffects(song, a, 33, flowChannel, tailLoopSpec{row: 33}); err != nil {
		return nil, ids, err
	}
	if err := appendEffects(song, b, 32, flowChannel, jumpBreak{
		order: 2,
		row:   1,
	}); err != nil {
		return nil, ids, err
	}
	return song, ids, nil
}

func putLead(
	song *sequencer.Song[float32], id sequencer.PatternID, start int, melody []event,
	instruments [instrumentCount]sequencer.InstrumentID, pcm bool,
) error {
	row := start
	for _, event := range melody {
		if event.note == "" {
			if err := song.SetCell(id, row, melodyChannel, sequencer.Cell{Action: sequencer.NoteRelease}); err != nil {
				return err
			}
			row += event.rows
			continue
		}
		patch := leadFM
		if pcm {
			switch {
			case row < 16:
				patch = forward
			case row < 24:
				patch = pingPong
			default:
				patch = sustain
			}
		}
		cell, err := noteCell(event.note, instruments[patch], .58)
		if err != nil {
			return err
		}
		if err := song.SetCell(id, row, melodyChannel, cell); err != nil {
			return err
		}
		releaseTick := 3
		if patch == sustain {
			releaseTick = 1
		}
		if err := appendEffects(song, id, row+event.rows-1, melodyChannel, gateEffect(releaseTick)); err != nil {
			return err
		}
		row += event.rows
	}
	return nil
}

func noteCell(
	name string, instrument sequencer.InstrumentID, gain float64, effects ...sequencer.EffectSpec,
) (sequencer.Cell, error) {
	key, err := sequencer.ParseNoteName(name)
	if err != nil {
		return sequencer.Cell{}, err
	}
	return sequencer.Cell{
		Action:     sequencer.NoteTrigger,
		Key:        key,
		Instrument: instrument,
		Gain:       &gain,
		Effects:    effects,
	}, nil
}

func appendEffects(
	song *sequencer.Song[float32], id sequencer.PatternID, row, channel int, effects ...sequencer.EffectSpec,
) error {
	cell, err := song.Cell(id, row, channel)
	if err != nil {
		return err
	}
	cell.Effects = append(cell.Effects, effects...)
	return song.SetCell(id, row, channel, cell)
}
