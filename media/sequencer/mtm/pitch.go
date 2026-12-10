package mtm

// OpenMPT plays MTM with the FastTracker 2 Amiga period table, in quarter
// MOD period units. The table is indexed in eighths of a semitone.
var openMPTPeriods = [...]int{
	907, 900, 894, 887, 881, 875, 868, 862, 856, 850, 844, 838, 832, 826, 820, 814,
	808, 802, 796, 791, 785, 779, 774, 768, 762, 757, 752, 746, 741, 736, 730, 725,
	720, 715, 709, 704, 699, 694, 689, 684, 678, 675, 670, 665, 660, 655, 651, 646,
	640, 636, 632, 628, 623, 619, 614, 610, 604, 601, 597, 592, 588, 584, 580, 575,
	570, 567, 563, 559, 555, 551, 547, 543, 538, 535, 532, 528, 524, 520, 516, 513,
	508, 505, 502, 498, 494, 491, 487, 484, 480, 477, 474, 470, 467, 463, 460, 457,
	453, 450, 447, 443, 440, 437, 434, 431,
}

const (
	minPeriod   = 64
	maxPeriod   = 32767
	periodScale = 4
)

func notePeriod(note uint8, finetune int8) int {
	key := int(note) + 24
	index := min(max((key%12)*8+int(finetune)+8, 0), len(openMPTPeriods)-1)
	return (openMPTPeriods[index] << 5) >> (key / 12)
}

func sourceHz(period int) float64 {
	const frequencyScale = 16 // OpenMPT retains four fractional bits.
	period = min(max(period, minPeriod), maxPeriod)
	return float64(sampleRate*1712*frequencyScale/period) / frequencyScale
}

var openMPTSine = [...]int{
	0, 12, 25, 37, 49, 60, 71, 81, 90, 98, 106, 112, 117, 122, 125, 126,
	127, 126, 125, 122, 117, 112, 106, 98, 90, 81, 71, 60, 49, 37, 25, 12,
	0, -12, -25, -37, -49, -60, -71, -81, -90, -98, -106, -112, -117, -122, -125, -126,
	-127, -126, -125, -122, -117, -112, -106, -98, -90, -81, -71, -60, -49, -37, -25, -12,
}

func (s *channelState) openMPTVibrato(advance bool) int {
	if s.period == 0 {
		return 0
	}
	// Tick zero uses the current phase. Later ticks sample it before advancing.
	level := openMPTSine[s.vibratoPhase&63]
	if advance {
		s.vibratoPhase += s.vibrato >> 4
	}
	return s.period - level*int(s.vibrato&15)/32
}

// Renaissance stores pitch as a rate that it divides by 63 before writing
// the GF1 frequency register. It applies finetune before shifting by octave.
var renaissanceRates = [...]uint32{
	6934, 7346, 7784, 8248, 8736, 9256, 9808,
	10390, 11008, 11662, 12356, 13092, 13870,
}

const renaissancePeriodNumerator = 1712 * 6934 << 8

func renaissanceNoteRate(note uint8, finetune int8) uint32 {
	key := note % 12
	rate := renaissanceRates[key]
	if finetune > 0 {
		rate += (renaissanceRates[key+1] - rate) / 7 * uint32(finetune)
	} else if finetune < 0 {
		previous := renaissanceRates[11] / 2
		if key != 0 {
			previous = renaissanceRates[key-1]
		}
		rate -= (rate - previous) / 8 * uint32(-int(finetune))
	}
	return rate << (note / 12)
}

// slideRenaissanceRate truncates both conversions through the editor's
// 1/256-period units. A positive delta raises the pitch.
func slideRenaissanceRate(rate uint32, delta int) uint32 {
	if rate == 0 || delta == 0 {
		return rate
	}
	period := renaissancePeriodNumerator/rate - uint32(delta)
	if period == 0 {
		return 0
	}
	return renaissancePeriodNumerator / period
}

func renaissancePitchStep(rate uint32) uint32 {
	// The low bit of the GF1 frequency register is unused.
	return uint32(uint16(rate/63) >> 1)
}

var renaissanceSine = [...]int16{
	0, 24, 49, 73, 97, 120, 141, 161, 180, 197, 211, 224, 235, 243, 250, 253,
	254, 253, 250, 244, 235, 225, 212, 197, 180, 162, 141, 120, 97, 74, 50, 25,
	0, -24, -49, -73, -97, -119, -141, -161, -179, -196, -211, -224, -235, -243, -249, -253,
	-254, -253, -250, -244, -235, -225, -212, -197, -180, -162, -142, -120, -98, -74, -50, -25,
}

type renaissancePitch struct {
	rate, target, vibratoCenter uint32
	note, phase                 uint8
	vibrating                   bool
}

func (p *renaissancePitch) start(note uint8, finetune int8) {
	p.note = note
	p.rate = renaissanceNoteRate(note, finetune)
	p.vibratoCenter = p.rate
}

func (p *renaissancePitch) enterRow(effect uint8, hasNote bool) {
	vibrating := effect == 4 || effect == 6
	// A note takes the editor's note path, preserving its vibrato phase.
	// An effect-only row restores the base pitch when it stops vibrato.
	if p.vibrating && !vibrating && !hasNote {
		p.rate = p.vibratoCenter
		p.phase = 0
	}
	if !p.vibrating {
		p.vibratoCenter = p.rate
	}
	p.vibrating = vibrating
}

func (p *renaissancePitch) advance(cell Cell, tick, porta int, vibrato uint8) {
	switch cell.Effect {
	case 0:
		if cell.Param != 0 && p.note != 0 {
			var offset uint8
			switch tick % 3 {
			case 1:
				offset = cell.Param >> 4
			case 2:
				offset = cell.Param & 15
			}
			// Arpeggio uses the untuned note table for all three pitches.
			p.rate = renaissanceNoteRate(p.note+offset, 0)
		}
	case 1:
		p.rate = slideRenaissanceRate(p.rate, int(cell.Param)<<8)
	case 2:
		p.rate = slideRenaissanceRate(p.rate, -int(cell.Param)<<8)
	case 3, 5:
		// The editor initializes portamento memory to one 1/256-period
		// unit. A nonzero 3xx stores its parameter in whole periods.
		delta := max(1, porta<<8)
		if p.target > p.rate && p.rate != 0 && renaissancePeriodNumerator/p.rate <= uint32(delta) {
			p.rate = p.target
		} else if p.target > p.rate {
			p.rate = min(slideRenaissanceRate(p.rate, delta), p.target)
		} else if p.target < p.rate {
			p.rate = max(slideRenaissanceRate(p.rate, -delta), p.target)
		}
	case 4, 6:
		p.rate = slideRenaissanceRate(p.vibratoCenter, renaissanceModulation(&p.phase, vibrato))
	}
}

func renaissanceModulation(phase *uint8, control uint8) int {
	*phase = (*phase + control>>4) & 63
	return int(renaissanceSine[*phase]) * int(control&15)
}
