package wma

import "math"

const (
	voiceNoPitch = iota
	voiceAsymmetric
	voiceQuarter
)

type voiceFrameKind struct {
	logBlocks int
	mode      int
	pairs     int
}

var voiceFrameKinds = [...]voiceFrameKind{
	{0, voiceNoPitch, 0}, {1, voiceNoPitch, 0},
	{1, voiceAsymmetric, 0}, {1, voiceAsymmetric, 2}, {1, voiceAsymmetric, 5},
	{2, voiceAsymmetric, 0}, {2, voiceAsymmetric, 2}, {2, voiceAsymmetric, 5},
	{1, voiceQuarter, 0}, {1, voiceQuarter, 2}, {1, voiceQuarter, 5},
	{2, voiceQuarter, 0}, {2, voiceQuarter, 2}, {2, voiceQuarter, 5},
	{3, voiceQuarter, 0}, {3, voiceQuarter, 2}, {3, voiceQuarter, 5},
}

func (d *Voice) speechFrame(r *bitReader, frame int, next []float64) error {
	kind := d.types.read(r)
	if r.err != nil {
		return r.err
	}
	if kind < 0 {
		return malformed("unmapped Voice frame type")
	}
	descriptor := voiceFrameKinds[kind]
	blocks := 1 << descriptor.logBlocks
	size := voiceFrameSamples / blocks
	position := frame * voiceFrameSamples
	silenceGain := float32(0)
	if kind == 0 {
		silenceGain = voiceSilenceGain[r.read(8)]
	}
	var window voicePulseWindow
	pitchOrigin, pitchEnd := d.pitch, d.pitch
	slope := 0
	if descriptor.mode == voiceAsymmetric {
		pitchEnd = min(d.minPitch+r.read(d.pitchBits), d.maxPitch-1)
		diff := pitchEnd - pitchOrigin
		if d.previousMode == voiceNoPitch || 20*max(diff, -diff) > pitchEnd+pitchOrigin {
			pitchOrigin = pitchEnd
		}
		slope = (pitchEnd - pitchOrigin) * 65536 / voiceFrameSamples
	}
	var pitches [8]int
	if descriptor.mode == voiceAsymmetric {
		for b := range blocks {
			weight := 2*b + 1
			pitches[b] = 4 * ((weight*pitchEnd + (2*blocks-weight)*pitchOrigin + blocks) >> (descriptor.logBlocks + 1))
		}
	}
	if kind == 2 {
		// The window coordinate follows the asymmetric pitch field.
		window.readIndex(r)
		window.configure(pitches[0]/4, pitches[1]/4)
	}
	fieldState := 0
	for block := range blocks {
		from := position + block*size
		local := d.history + from
		dest := d.excitation[local : local+size]
		if descriptor.mode == voiceQuarter {
			field := 0
			if block == 0 {
				field = r.read(d.blockBits)
			} else {
				field = fieldState - d.deltaHalf + r.read(d.deltaBits)
			}
			fieldState = min(max(field, d.deltaHalf), d.blockRange-d.deltaHalf)
			pitches[block] = d.quarterPitch(field)
		}
		switch kind {
		case 0:
			clear(d.gainErrors[:])
			d.fillNoise(dest, block, silenceGain)
		case 1:
			clear(d.gainErrors[:])
			offset := r.read(8)
			gain := voiceFixedGain[r.read(6)]
			for i := range dest {
				dest[i] = voiceNoise[offset+i] * gain
			}
		default:
			var pulses [80]float32
			if kind == 2 {
				if !window.readPulses(r, pulses[:size], block, pitches[block]/4) {
					d.fillNoise(dest, block, silenceGain)
					clear(d.gainErrors[:])
					break
				}
			} else {
				voiceInnovation(r, pulses[:size], 5-descriptor.logBlocks, descriptor.pairs)
			}
			adaptive, fixed := d.readGains(r, descriptor.logBlocks)
			if descriptor.mode == voiceAsymmetric {
				d.interpolateAsymmetric(local, block*size, size, pitchOrigin, slope)
			} else {
				d.interpolateQuarter(local, size, pitches[block])
			}
			for i, pulse := range pulses[:size] {
				dest[i] = adaptive*dest[i] + fixed*pulse
			}
		}
		if r.err != nil {
			return r.err
		}
		var lpc [16]float32
		voiceLPC(lpc[:d.order], d.lsf[:d.order], next, (float64(block)+0.5)/float64(blocks))
		voiceSynthesize(d.synth, d.order+from, dest, lpc[:d.order])
	}
	d.pitch = 0
	switch descriptor.mode {
	case voiceAsymmetric:
		d.pitch = pitchEnd
	case voiceQuarter:
		d.pitch = pitches[blocks-1] / 4
	}
	d.previousMode = descriptor.mode
	d.frameNumber = (d.frameNumber + 1) % 65535
	synthesized := d.synth[d.order+position : d.order+position+voiceFrameSamples]
	d.filter.apply(d.output[position:position+voiceFrameSamples], synthesized, d.lsf[:d.order], next, kind, pitches[:blocks])
	return r.err
}

func (d *Voice) quarterPitch(field int) int {
	a, b, c, end := d.pitchTable[0], d.pitchTable[1], d.pitchTable[2], d.pitchTable[3]
	first, second := (b-a)*4, (c-b)*2
	if field < first {
		return 4*a + field
	}
	field -= first
	if field < second {
		return 4*b + 2*field
	}
	return 4 * min(c+field-second, end)
}

func (d *Voice) fillNoise(out []float32, block int, gain float32) {
	x := (1877*block + d.frameNumber) % 65535
	value := uint16((int64(x) * 49995) / int64(5*(x%9)+6))
	offset := int(value) % (len(voiceNoise) - len(out))
	for i := range out {
		out[i] = voiceNoise[offset+i] * gain
	}
}

func (d *Voice) readGains(r *bitReader, depth int) (adaptive, fixed float32) {
	index := r.read(7)
	logGain := voiceLogGain[index]
	var prediction float32
	for i, weight := range [...]float32{0.8169, -0.06545, 0.1726, 0.0185, -0.0359, 0.0458} {
		prediction += weight * d.gainErrors[i]
	}
	advance := 8 >> depth
	copy(d.gainErrors[advance:], d.gainErrors[:])
	for i := range advance {
		d.gainErrors[i] = min(max(logGain, -2.9957322736), 1.6094379124)
	}
	return voiceAdaptiveGain[index], float32(math.Exp(float64(prediction - 5.2409161640 + logGain)))
}

func (d *Voice) interpolateAsymmetric(start, offset, size, origin, slope int) {
	for n := 0; n < size; {
		pitchFixed := origin*65536 + slope*(offset+n)
		pitch := (pitchFixed + 0x6fff) >> 16
		phaseFixed := (pitch*65536-pitchFixed)*8 + 0x58000
		phase := phaseFixed >> 16
		run := size - n
		if slope != 0 {
			edge := phaseFixed &^ 65535
			if slope < 0 {
				edge += 65536
			}
			run = min(max((phaseFixed-edge)/slope/8, 1), run)
		}
		d.interpolatePitch(start+n, run, pitch, phase, 9, 17, voiceSinc[:])
		n += run
	}
}

func (d *Voice) interpolateQuarter(start, size, pitch int) {
	if pitch&3 == 0 {
		for i := start; i < start+size; i++ {
			d.excitation[i] = d.excitation[i-(pitch>>2)]
		}
		return
	}
	d.interpolatePitch(start, size, pitch>>2, pitch&3, 8, 4, voiceHamming[:])
}

func (d *Voice) interpolatePitch(start, size, pitch, phase, taps, stride int, weights []float32) {
	for i := start; i < start+size; i++ {
		source := i - pitch
		var sample float32
		for tap := range taps {
			sample += d.excitation[source+tap] * weights[tap*stride+phase]
			sample += d.excitation[source-tap-1] * weights[(tap+1)*stride-phase]
		}
		d.excitation[i] = sample
	}
}

func voiceInnovation(r *bitReader, pulses []float32, width, pairs int) {
	for track := range 5 {
		sign := float32(2*r.read(1) - 1)
		first := r.read(width)
		pulses[first*5+track] += sign
		if track < pairs {
			second := r.read(width)
			if second > first {
				sign = -sign
			}
			pulses[second*5+track] += sign
		}
	}
}
