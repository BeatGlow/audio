package it

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/media/sequencer/internal/module"
)

// Key maps an IT note to a transposed note and a one-based sample number.
type Key struct {
	Note, Sample uint8
}

// EnvelopePoint is a native tracker tick and its signed value.
type EnvelopePoint struct {
	Tick  int
	Value int8
}

// Envelope contains native interpolation points and loop indices.
type Envelope struct {
	Flags, LoopStart, LoopEnd, SustainStart, SustainEnd uint8
	Points                                              []EnvelopePoint
}

// Instrument contains the native IT keymap, voice actions and envelopes.
type Instrument struct {
	Name, Filename                                 string
	NewNoteAction, DuplicateCheck, DuplicateAction uint8
	Fadeout                                        int
	PitchPanSeparation                             int8
	PitchPanCenter, GlobalVolume, Pan              uint8
	RandomVolume, RandomPan                        uint8
	FilterCutoff, FilterResonance                  uint8
	MIDIChannel, MIDIProgram                       uint8
	MIDIBank                                       int
	Keys                                           [120]Key
	VolumeEnvelope, PanEnvelope, PitchEnvelope     Envelope
}

func readInstrument(data []byte, offset int64, version int) (Instrument, error) {
	size := int64(550)
	if version < 0x200 {
		size = 554
	}
	h, err := module.Span(data, offset, size)
	if err != nil {
		return Instrument{}, err
	}
	if string(h[:4]) != "IMPI" {
		return Instrument{}, errors.New("invalid instrument signature")
	}
	inst := Instrument{
		Name: module.Name(h[32:58]), Filename: module.Name(h[4:16]),
		NewNoteAction: h[17], DuplicateCheck: h[18], DuplicateAction: h[19],
		Fadeout: module.U16(h[20:]), PitchPanSeparation: int8(h[22]), PitchPanCenter: h[23],
		GlobalVolume: h[24], Pan: h[25], RandomVolume: h[26], RandomPan: h[27],
		FilterCutoff: h[58], FilterResonance: h[59], MIDIChannel: h[60], MIDIProgram: h[61], MIDIBank: module.U16(h[62:]),
	}
	for note := range inst.Keys {
		inst.Keys[note] = Key{Note: h[64+2*note], Sample: h[65+2*note]}
	}
	if version < 0x200 {
		inst = readOldInstrument(inst, h)
	} else {
		for i, envelope := range []*Envelope{&inst.VolumeEnvelope, &inst.PanEnvelope, &inst.PitchEnvelope} {
			raw := h[304+i*82:]
			if raw[1] > 25 {
				return Instrument{}, errors.New("instrument envelope exceeds 25 points")
			}
			*envelope = Envelope{
				Flags: raw[0], LoopStart: raw[2], LoopEnd: raw[3],
				SustainStart: raw[4], SustainEnd: raw[5],
				Points: make([]EnvelopePoint, raw[1]),
			}
			for j := range envelope.Points {
				envelope.Points[j] = EnvelopePoint{Tick: module.U16(raw[7+j*3:]), Value: int8(raw[6+j*3])}
			}
		}
	}
	for _, envelope := range []*Envelope{&inst.VolumeEnvelope, &inst.PanEnvelope, &inst.PitchEnvelope} {
		if err := envelope.validate(); err != nil {
			return Instrument{}, err
		}
	}
	return inst, nil
}

func readOldInstrument(inst Instrument, raw []byte) Instrument {
	inst.NewNoteAction, inst.DuplicateCheck, inst.DuplicateAction = raw[26], raw[27]&1, 0
	inst.Fadeout, inst.GlobalVolume, inst.Pan = module.U16(raw[24:])*2, 128, 160
	inst.PitchPanCenter, inst.PitchPanSeparation = 60, 0
	inst.RandomVolume, inst.RandomPan, inst.FilterCutoff, inst.FilterResonance = 0, 0, 0, 0
	inst.MIDIChannel, inst.MIDIProgram, inst.MIDIBank = 0, 0, 0
	inst.VolumeEnvelope = Envelope{
		Flags: raw[17], LoopStart: raw[18], LoopEnd: raw[19], SustainStart: raw[20], SustainEnd: raw[21],
	}
	for i := 504; i < 554 && (raw[i] != 255 || raw[i+1] != 255); i += 2 {
		inst.VolumeEnvelope.Points = append(inst.VolumeEnvelope.Points, EnvelopePoint{Tick: int(raw[i]), Value: int8(raw[i+1])})
	}
	return inst
}

func (e *Envelope) validate() error {
	if e.Flags&1 == 0 {
		return nil
	}
	if len(e.Points) == 0 {
		e.Flags &^= 1
		return nil
	}
	for i := 1; i < len(e.Points); i++ {
		if e.Points[i].Tick < e.Points[i-1].Tick {
			return errors.New("instrument envelope ticks are out of order")
		}
	}
	for _, loop := range []struct {
		flag, start, end uint8
	}{
		{flag: 2, start: e.LoopStart, end: e.LoopEnd},
		{flag: 4, start: e.SustainStart, end: e.SustainEnd},
	} {
		if e.Flags&loop.flag != 0 && (loop.start > loop.end || int(loop.end) >= len(e.Points)) {
			return fmt.Errorf("invalid instrument envelope loop %d to %d", loop.start, loop.end)
		}
	}
	return nil
}
