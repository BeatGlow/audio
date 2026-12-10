package wavpack

type wavPackPass struct {
	term    int
	delta   int32
	weights [2]int32
	history [2][8]int32
}

func wavPackWeight(b byte) int32 {
	weight := int32(int8(b)) * 8
	if weight > 0 {
		weight += (weight + 64) / 128
	}
	return weight
}

func wavPackApply(weight, sample int32) int32 {
	return int32((int64(weight)*int64(sample) + 512) >> 10)
}

func wavPackPasses(storage []wavPackPass, terms, weights, history []byte, width int) ([]wavPackPass, error) {
	if len(terms) > len(storage) || len(weights)%width != 0 || len(weights)/width > len(terms) {
		return nil, wavPackInvalid("invalid decorrelation filter count")
	}
	passes := storage[:len(terms)]
	for i, code := range terms {
		term := int(code&31) - 5
		switch {
		case term >= 1 && term <= 8, term == 17, term == 18:
		case width == 2 && term >= -3 && term < 0:
		default:
			return nil, wavPackInvalid("invalid decorrelation filter term")
		}
		pass := &passes[len(passes)-1-i]
		pass.term, pass.delta = term, int32(code>>5)
		if len(weights) > 0 {
			for ch := range width {
				pass.weights[ch] = wavPackWeight(weights[ch])
			}
			weights = weights[width:]
		}
		if len(history) == 0 {
			continue
		}
		count := term
		switch {
		case term < 0:
			count = 1
		case term > 8:
			count = 2
		}
		if len(history) < count*width*2 {
			return nil, wavPackInvalid("truncated decorrelation history")
		}
		for j := range count * width {
			ch, sample := j%width, j/width
			if term > 8 {
				ch, sample = j/count, j%count
			}
			pass.history[ch][sample] = wavPackSignedLog(history)
			history = history[2:]
		}
	}
	if len(history) != 0 {
		return nil, wavPackInvalid("extra decorrelation history")
	}
	return passes, nil
}

func (p *wavPackPass) apply(value *[2]int32, exact *[2]int32, width, frame int, cross bool) {
	predict := func(ch int, reference, exactReference int32) {
		if cross {
			exact[ch] += wavPackApply(p.weights[ch], exactReference)
		}
		residual := value[ch]
		value[ch] += wavPackApply(p.weights[ch], reference)
		if residual != 0 && reference != 0 {
			step := p.delta
			if (residual ^ reference) < 0 {
				step = -step
			}
			p.weights[ch] += step
			if p.term < 0 {
				p.weights[ch] = min(max(p.weights[ch], -1024), 1024)
			}
		}
	}

	switch p.term {
	case -1:
		reference := p.history[0][0]
		predict(0, reference, reference)
		predict(1, value[0], exact[0])
		p.history[0][0] = value[1]
	case -2:
		reference := p.history[1][0]
		predict(1, reference, reference)
		predict(0, value[1], exact[1])
		p.history[1][0] = value[0]
	case -3:
		left, right := p.history[0][0], p.history[1][0]
		predict(0, left, left)
		predict(1, right, right)
		p.history[0][0], p.history[1][0] = value[1], value[0]
	default:
		for ch := range width {
			h := &p.history[ch]
			switch p.term {
			case 17, 18:
				var reference int32
				if p.term == 17 {
					reference = 2*h[0] - h[1]
				} else if cross {
					reference = (3*h[0] - h[1]) >> 1
				} else {
					reference = h[0] + ((h[0] - h[1]) >> 1)
				}
				predict(ch, reference, reference)
				h[0], h[1] = value[ch], h[0]
			default:
				reference := h[frame&7]
				predict(ch, reference, reference)
				h[(frame+p.term)&7] = value[ch]
			}
		}
	}
}

func wavPackStereo(pair [2]int32) [2]int32 {
	right := pair[1] - (pair[0] >> 1)
	return [2]int32{pair[0] + right, right}
}

type wavPackShaping struct {
	previous [2]int32
	weight   [2]int32
	step     [2]int32
	modern   bool
}

func (s *wavPackShaping) init(data []byte, width int) error {
	switch len(data) {
	case 0:
	case 2:
		for ch := range width {
			s.weight[ch] = wavPackWeight(data[ch]) << 16
		}
	case 4 * width, 6 * width:
		for ch := range width {
			at := 4 * ch
			s.previous[ch], s.weight[ch] = wavPackSignedLog(data[at:]), wavPackSignedLog(data[at+2:])
		}
		if len(data) == 6*width {
			for ch := range width {
				s.step[ch] = wavPackSignedLog(data[4*width+2*ch:])
			}
		}
	default:
		return wavPackInvalid("invalid noise shaping metadata")
	}
	return nil
}

func (s *wavPackShaping) undo(ch int, lossy, exact int32) int32 {
	s.weight[ch] += s.step[ch]
	weight := s.weight[ch] >> 16
	adjustment := -wavPackApply(weight, s.previous[ch])
	difference := exact - lossy
	if s.modern && weight < 0 && adjustment != 0 {
		if adjustment == s.previous[ch] {
			if adjustment < 0 {
				adjustment++
			} else {
				adjustment--
			}
		}
		s.previous[ch] = adjustment - difference
	} else {
		s.previous[ch] = -difference
	}
	return exact - adjustment
}
