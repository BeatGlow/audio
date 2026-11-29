package mtm

import (
	"slices"
	"testing"
)

func TestRenaissanceVibratoResumesPhaseAfterAnInterruptedNote(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hasNote bool
		want    uint32
	}{
		{
			"retrigger retains phase",
			true,
			1738,
		},
		{
			"empty row resets phase",
			false,
			1788,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pitch renaissancePitch
			pitch.start(48, 0)
			pitch.enterRow(4, false)
			// Eleven A3 effect ticks leave phase 46 before the interruption.
			for tick := 1; tick <= 11; tick++ {
				pitch.advance(Cell{Effect: 4}, tick, 0, 0xa3)
			}
			pitch.enterRow(0, tc.hasNote)
			if tc.hasNote {
				pitch.start(48, 0)
			}
			pitch.enterRow(4, false)
			pitch.advance(Cell{Effect: 4}, 1, 0, 0xa2)
			if got := pitch.rate / 63; got != tc.want {
				t.Errorf("resumed vibrato GF1 frequency = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRenaissancePortamentoKeepsTheDestinationAcrossNewNotes(t *testing.T) {
	var pitch renaissancePitch
	pitch.start(36, 0)
	pitch.advance(Cell{Effect: 3}, 1, 4, 0)
	if got := pitch.rate / 63; got != 864 {
		t.Errorf("portamento before setting a destination: GF1 frequency = %d, want 864", got)
	}
	pitch.target = renaissanceNoteRate(48, 0)
	pitch.start(36, 0)
	pitch.advance(Cell{Effect: 3}, 1, 4, 0)
	if got := pitch.rate / 63; got != 897 {
		t.Errorf("portamento after restarting the note: GF1 frequency = %d, want 897", got)
	}
}

func TestRenaissancePortamentoUsesTheDefaultPeriodIncrement(t *testing.T) {
	// Geometric Shadows, order 6, channel 8. The 502 row follows a
	// sustained downward slide and has no prior 3xx speed or target.
	pitch := renaissancePitch{rate: 20819}
	for tick := 1; tick <= 6; tick++ {
		pitch.advance(Cell{
			Effect: 5,
			Param:  2,
		}, tick, 0, 0)
		if want := uint32(20819 - tick); pitch.rate != want {
			t.Fatalf("502 tick %d: rate = %d, want %d", tick, pitch.rate, want)
		}
	}
	for tick := 1; tick <= 5; tick++ {
		pitch.advance(Cell{
			Effect: 2,
			Param:  15,
		}, tick, 0, 0)
	}
	if got := pitch.rate / 63; got != 291 {
		t.Errorf("20F after 502: GF1 frequency = %d, want 291", got)
	}
}

func TestRenaissanceGF1PitchRegisters(t *testing.T) {
	// Frequency register writes from MultiTracker 1.01b, with 32 active voices.
	for _, fixture := range []struct {
		first uint8
		fine  int8
		want  []uint32
	}{
		{
			1,
			0,
			[]uint32{116, 123, 130, 138, 146, 155, 164, 174, 185, 196, 207, 220, 233},
		},
		{
			24,
			-3,
			[]uint32{431, 456, 483, 512},
		},
		{
			36,
			0,
			[]uint32{880, 932, 988, 1047, 1109, 1175, 1245, 1319, 1397, 1480, 1569, 1662},
		},
		{
			60,
			13,
			[]uint32{3905, 4140, 4389, 4645},
		},
	} {
		for i, want := range fixture.want {
			note := fixture.first + uint8(i)
			rate := renaissanceNoteRate(note, fixture.fine)
			if got := rate / 63; got != want || renaissancePitchStep(rate) != want>>1 {
				t.Errorf("note %d finetune %d: register %d and step %d, want %d and %d",
					note, fixture.fine, got, renaissancePitchStep(rate), want, want>>1)
			}
		}
	}
}

func TestRenaissanceGF1PitchEffects(t *testing.T) {
	// These sequences are successive GF1 writes from the pitch-effect fixture.
	for _, fixture := range []struct {
		name  string
		note  uint8
		cell  Cell
		setup func(*renaissancePitch)
		want  []uint32
	}{
		{
			"slide at high pitch",
			60,
			Cell{
				Effect: 1,
				Param:  1,
			},
			nil,
			[]uint32{3589, 3658, 3731, 3806, 3885, 3966},
		},
		{
			"arpeggio lookup",
			38,
			Cell{Param: 0xf1},
			nil,
			[]uint32{2350, 1047, 988, 2350, 1047},
		},
		{
			"vibrato phase advances before write",
			38,
			Cell{
				Effect: 4,
				Param:  0x31,
			},
			nil,
			[]uint32{989, 991, 992, 993, 993, 993},
		},
		{
			"portamento stops at target",
			38,
			Cell{
				Effect: 3,
				Param:  7,
			},
			func(p *renaissancePitch) {
				p.target = renaissanceNoteRate(42, 0)
			},
			[]uint32{1026, 1066, 1110, 1158, 1210, 1245},
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var pitch renaissancePitch
			pitch.start(fixture.note, 0)
			pitch.enterRow(fixture.cell.Effect, fixture.cell.Note != 0)
			if fixture.setup != nil {
				fixture.setup(&pitch)
			}
			got := make([]uint32, len(fixture.want))
			for i := range got {
				pitch.advance(fixture.cell, i+1, 7, 0x31)
				got[i] = pitch.rate / 63
			}
			if !slices.Equal(got, fixture.want) {
				t.Errorf("register writes %v, want %v", got, fixture.want)
			}
		})
	}
}
