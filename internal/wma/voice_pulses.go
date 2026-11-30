package wma

type voicePulseWindow struct {
	index, width, next int
	extended           bool
	count, first       [2]int
}

func (w *voicePulseWindow) readIndex(r *bitReader) {
	w.index = r.read(6)
	if w.index >= 54 {
		w.extended = true
		w.index += (w.index-54)*3 + r.read(2)
	}
}

func (w *voicePulseWindow) configure(p0, p1 int) {
	w.width = 16
	if min(p0, p1) > 32 {
		w.width = 24
	}
	initial := int(voiceWindowOffsets[w.index])
	offset := initial
	for offset < 0 {
		offset += p0
	}
	w.count[0] = (p0 - 1 + 80 - offset) / p0
	w.first[0] = offset - w.width/2
	offset += w.count[0] * p0
	w.count[1] = (p1 - 1 + 160 - offset) / p1
	w.first[1] = offset - 80 - w.width/2
	if initial < 80 {
		for w.first[1]-p1+w.width > 0 {
			w.first[1] -= p1
		}
		if initial < 0 {
			for w.first[0]-p0+w.width > 0 {
				w.first[0] -= p0
			}
		}
	}
}

func voiceRepeat(pulses []float32, position, pitch int, sign float32) {
	for position < 0 {
		position += pitch
	}
	for ; position < len(pulses); position += pitch {
		pulses[position] += sign
	}
}

func (w *voicePulseWindow) readPulses(r *bitReader, pulses []float32, block, pitch int) bool {
	width := 12
	if w.extended && block == 0 {
		width = 10
	}
	field := r.read(width)
	from := w.first[block]
	if w.count[block] > 0 {
		tracks, group := 3, 4
		if w.width == 16 {
			tracks, group = 4, 3
		}
		mask := 1 << (group - 1)
		for i := tracks - 1; i >= 0; i-- {
			position := (field&(mask-1))*tracks + i + from
			sign := float32(1 - 2*((field&mask)>>(group-1)))
			voiceRepeat(pulses, position, pitch, sign)
			field >>= group
		}
	} else {
		index := (field & 511) >> 1
		sign := float32(1 - 2*((field>>9)&1))
		distance, second := 1, index+1
		switch {
		case index >= 231:
			distance, second = 7, second-225
		case index >= 156:
			distance, second = 5, second-152
		case index >= 79:
			distance, second = 3, second-77
		}
		if second < len(pulses) {
			pulses[second-distance] += sign
			pulses[second] += sign * float32(1-2*(field&1))
		} else {
			r.err = malformed("invalid Voice pulse position")
			return false
		}
	}
	span := 16
	if w.count[0] > 0 {
		span = 32
		if block == 1 {
			span = 8
			if w.count[1] > 0 {
				from = w.next
			}
		}
	}
	var occupied [80]bool
	start := 0
	if w.count[block] > 0 {
		for from+w.width < 1 {
			from += pitch
		}
		start = from - span/2
		for i := from; i < len(pulses); i += pitch {
			for j := max(i, 0); j < min(i+w.width, len(pulses)); j++ {
				occupied[j] = true
			}
		}
	}
	width = 4
	if w.count[0] > 0 {
		width = 5 - 2*block
	}
	wanted := r.read(width)
	selected := 0
	for i := start; wanted >= 0; i++ {
		p := i
		for p < 0 {
			p += pitch
		}
		if p >= len(pulses) {
			p = 0
			for p < len(pulses) && occupied[p] {
				p++
			}
			if p == len(pulses) {
				r.read(8)
				return false
			}
		}
		if !occupied[p] {
			occupied[p] = true
			selected = p
			wanted--
		}
	}
	voiceRepeat(pulses, selected, pitch, float32(1-2*r.read(1)))
	w.next = (pitch - (len(pulses)-selected)%pitch) % pitch
	return true
}
