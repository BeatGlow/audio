package sid

import "encoding/binary"

// blockLen is the most cycles handed to a [Mixer] at once. The arrays of a
// block take about 10 KiB, which stays in the L1 data cache.
const blockLen = 512

// scratch holds the per-voice arrays of the block being built and the
// component waveforms of combined waveforms.
type scratch struct {
	wave [3][blockLen]uint16
	env  [3][blockLen]uint8
	tri  [blockLen]uint16
	saw  [blockLen]uint16
	pul  [blockLen]uint16
}

// Output clocks len(buf) cycles and writes one mixer sample per cycle. The
// sample of a cycle is taken after that cycle's step. The mixer is called
// with blocks of at most blockLen cycles.
func (c *Chip) Output(buf []int32) {
	for len(buf) > 0 {
		n := min(len(buf), blockLen)
		first := c.now + 1
		c.run(n)
		b := &c.blk
		b.Cycle = first
		for i := range b.Wave {
			b.Wave[i] = c.scr.wave[i][:n]
			b.Env[i] = c.scr.env[i][:n]
		}
		c.mixer.MixBlock(b, buf[:n])
		buf = buf[n:]
	}
}

// run clocks n cycles (n <= blockLen) and leaves the waveform and envelope
// of every cycle in the scratch arrays. Runs without a sync edge or a
// combined noise write-back are generated in bulk. The other cycles take a
// full step.
func (c *Chip) run(n int) {
	s := c.scr
	b := &c.blk
	f := &c.frame
	b.Model = c.model
	b.Cutoff, b.Resonance, b.Route, b.Mode, b.Volume = f.Cutoff, f.Resonance, f.Route, f.Mode, f.Volume
	b.Regs = &c.regs
	pos := 0
	for pos < n {
		h := c.runHorizon()
		rem := n - pos
		step := h-1 < uint64(rem) // a full step follows the bulk run
		k := rem
		if step {
			k = int(h - 1)
		}
		if k > 0 {
			statBulk(uint64(k))
			c.flushPending()
			c.generate(pos, k)
			c.bulkOsc(uint64(k))
			c.now += uint64(k)
			pos += k
		}
		if step {
			statCount()
			statStep()
			c.step()
			c.now++
			for i := range c.v {
				s.wave[i][pos] = c.wave(i, false)
				s.env[i][pos] = c.v[i].env.level
			}
			pos++
		}
	}
}

// generate writes the waveform and envelope of the k cycles after the
// current state to the scratch arrays from index pos, and advances the
// envelopes. The oscillators are advanced by the caller (bulkOsc).
func (c *Chip) generate(pos, k int) {
	s := c.scr
	for i := range c.v {
		v := &c.v[i]
		c.genWave(i, pos, k)
		v.env.skipWrites(uint64(k))
		v.env.fill(s.env[i][pos:pos+k], k)
	}
}

// ringSource returns the start value and the step per cycle of the value
// XORed into the triangle of voice i for ring modulation: the complement of
// the source accumulator (see [ringIn]), which falls by the source step.
func (c *Chip) ringSource(i int) (r, rf uint32) {
	src := &c.v[(i+2)%3]
	return ^src.acc & accMask, -src.accFreq() & accMask
}

// regStart returns the start accumulator for a generator whose first sample
// follows one step, for a waveform that reads the accumulator without delay
// on the 6581 and one clock late on the 8580 (sawtooth, triangle and the
// ring modulation source).
func (c *Chip) regStart(a, f uint32) uint32 {
	if c.model == Model8580 {
		return (a - f) & accMask
	}
	return a
}

// accFreq returns the amount the accumulator of v grows per cycle.
func (v *voice) accFreq() uint32 {
	if v.ctrl&ctrlTest != 0 {
		return 0
	}
	return uint32(v.freq)
}

// genWave writes the waveform of voice i for the k cycles after the current
// state to scratch wave[i][pos:pos+k].
func (c *Chip) genWave(i, pos, k int) {
	s := c.scr
	v := &c.v[i]
	dst := s.wave[i][pos : pos+k]
	sel := v.ctrl >> 4
	if sel == 0 {
		n := 0
		if v.holdVal != 0 {
			end := int(c.par.holdEnd()) - int(v.holdAge) - 1
			n = min(k, max(end, 0))
		}
		// The held output only changes at waveHold and every holdStep
		// clocks after it, so it is filled in constant runs.
		for j := 0; j < n; {
			age := v.holdAge + uint32(j) + 1
			next := c.par.waveHold
			if age >= next {
				next += ((age-next)/c.par.holdStep + 1) * c.par.holdStep
			}
			m := min(n-j, int(next-age))
			fill16(dst[j:j+m], c.par.holdAt(v.holdVal, age))
			j += m
		}
		clear(dst[n:])
		return
	}
	if v.noiseCombined() {
		if c.andCombine {
			c.genAndNoise(i, pos, k)
		} else if c.fitted {
			c.genFittedNoise(i, pos, k)
		} else {
			c.genCombinedNoise(i, pos, k)
		}
		return
	}
	a, f := v.acc, v.accFreq()
	test := v.ctrl&ctrlTest != 0
	ta := c.regStart(a, f)
	pa := (a - f) & accMask
	var tri, saw, pul, noi []uint16
	shifted := c.fitted && sel&SelTriangle != 0 && sel&SelSawtooth != 0
	if sel&SelTriangle != 0 && !shifted {
		tri = dst
		if sel&(sel-1) != 0 {
			tri = s.tri[pos : pos+k]
		}
		var r, rf uint32
		if v.ctrl&ctrlRing != 0 {
			r, rf = c.ringSource(i)
			r = c.regStart(r, rf)
		}
		genTriangle(tri, ta, f, r, rf)
	}
	if sel&SelSawtooth != 0 {
		saw = dst
		if sel&(sel-1) != 0 {
			saw = s.saw[pos : pos+k]
		}
		genSawtooth(saw, ta, f)
	}
	if sel&SelPulse != 0 {
		pul = dst
		if sel&(sel-1) != 0 {
			pul = s.pul[pos : pos+k]
		}
		if test {
			fill16(pul, 0xfff)
		} else {
			genPulse(pul, pa, f, v.pw)
		}
	}
	if sel&SelNoise != 0 {
		noi = dst
		if sel&(sel-1) != 0 {
			panic("sid: combined noise in genWave")
		}
		c.genNoise(noi, v, f)
	}
	if sel&(sel-1) == 0 {
		return
	}
	if c.andCombine {
		andWaves(dst, tri, saw, pul, noi)
		return
	}
	if c.fitted && c.fit[sel&15] != nil {
		fitWaves(dst, tri, saw, pul, shifted, c.fit[sel&15])
		return
	}
	var w Waves
	for t := range dst {
		if tri != nil {
			w.Triangle = tri[t]
		}
		if saw != nil {
			w.Sawtooth = saw[t]
		}
		if pul != nil {
			w.Pulse = pul[t]
		}
		if noi != nil {
			w.Noise = noi[t]
		}
		dst[t] = c.combine(c.model, sel, w) & 0xfff
	}
}

// fitWaves is [CombineFitted] over arrays: the input word of each cycle is
// the AND of the non-nil waveforms, with the sawtooth shifted left by one in
// place of the triangle when shifted is set, and dst is the table entry of
// that word.
func fitWaves(dst, tri, saw, pul []uint16, shifted bool, tbl *[4096]uint16) {
	switch {
	case shifted && pul == nil:
		saw = saw[:len(dst)]
		i := 0
		for ; i+4 <= len(dst); i += 4 {
			d, s := dst[i:i+4:i+4], saw[i:i+4:i+4]
			d[0] = tbl[s[0]&(s[0]<<1)&0xfff]
			d[1] = tbl[s[1]&(s[1]<<1)&0xfff]
			d[2] = tbl[s[2]&(s[2]<<1)&0xfff]
			d[3] = tbl[s[3]&(s[3]<<1)&0xfff]
		}
		for ; i < len(dst); i++ {
			dst[i] = tbl[saw[i]&(saw[i]<<1)&0xfff]
		}
	case shifted:
		saw, pul = saw[:len(dst)], pul[:len(dst)]
		i := 0
		for ; i+4 <= len(dst); i += 4 {
			d, s, p := dst[i:i+4:i+4], saw[i:i+4:i+4], pul[i:i+4:i+4]
			d[0] = tbl[s[0]&(s[0]<<1)&p[0]&0xfff]
			d[1] = tbl[s[1]&(s[1]<<1)&p[1]&0xfff]
			d[2] = tbl[s[2]&(s[2]<<1)&p[2]&0xfff]
			d[3] = tbl[s[3]&(s[3]<<1)&p[3]&0xfff]
		}
		for ; i < len(dst); i++ {
			dst[i] = tbl[saw[i]&(saw[i]<<1)&pul[i]&0xfff]
		}
	default:
		// Two of the three waveforms: the triangle and the sawtooth
		// never come together here.
		x, y := tri, saw
		if x == nil {
			x = saw
			y = pul
		} else if y == nil {
			y = pul
		}
		x, y = x[:len(dst)], y[:len(dst)]
		i := 0
		for ; i+4 <= len(dst); i += 4 {
			d, a, b := dst[i:i+4:i+4], x[i:i+4:i+4], y[i:i+4:i+4]
			d[0] = tbl[a[0]&b[0]&0xfff]
			d[1] = tbl[a[1]&b[1]&0xfff]
			d[2] = tbl[a[2]&b[2]&0xfff]
			d[3] = tbl[a[3]&b[3]&0xfff]
		}
		for ; i < len(dst); i++ {
			dst[i] = tbl[x[i]&y[i]&0xfff]
		}
	}
}

// andWaves is [CombineAND] over arrays: dst is the AND of the non-nil ones.
func andWaves(dst, tri, saw, pul, noi []uint16) {
	first := true
	for _, x := range [...][]uint16{tri, saw, pul, noi} {
		switch {
		case x == nil:
		case first:
			copy(dst, x)
			first = false
		default:
			and16(dst, x)
		}
	}
}

// and16 sets dst to the AND of dst and src.
func and16(dst, src []uint16) {
	src = src[:len(dst)]
	for i := range dst {
		dst[i] &= src[i]
	}
}

func fill16(dst []uint16, x uint16) {
	i := 0
	if n := len(dst) &^ 15; haveVec && n > 0 {
		fill16Vec(&dst[0], n, x)
		i = n
	}
	for ; i+4 <= len(dst); i += 4 {
		d := dst[i : i+4 : i+4]
		d[0], d[1], d[2], d[3] = x, x, x, x
	}
	for ; i < len(dst); i++ {
		dst[i] = x
	}
}

func fill8(dst []uint8, x uint8) {
	w := uint64(x) * 0x0101010101010101
	i := 0
	if n := len(dst) &^ 31; haveVec && n > 0 {
		fill8Vec(&dst[0], n, x)
		i = n
	}
	for ; i+8 <= len(dst); i += 8 {
		binary.LittleEndian.PutUint64(dst[i:], w)
	}
	for ; i < len(dst); i++ {
		dst[i] = x
	}
}

// The generators run the vector kernel over the multiple of 8 samples and the
// Go loop over the rest.

func genSawtooth(dst []uint16, a, f uint32) {
	if n := len(dst) &^ 7; haveVec && n > 0 {
		genSawtoothVec(&dst[0], n, a, f)
		a = (a + uint32(n)*f) & accMask
		dst = dst[n:]
	}
	genSawtoothGo(dst, a, f)
}

func genTriangle(dst []uint16, a, f, r, rf uint32) {
	if n := len(dst) &^ 7; haveVec && n > 0 {
		genTriangleVec(&dst[0], n, a, f, r, rf)
		a = (a + uint32(n)*f) & accMask
		r = (r + uint32(n)*rf) & accMask
		dst = dst[n:]
	}
	genTriangleGo(dst, a, f, r, rf)
}

func genPulse(dst []uint16, a, f uint32, pw uint16) {
	if n := len(dst) &^ 7; haveVec && n > 0 {
		genPulseVec(&dst[0], n, a, f, uint32(pw))
		a = (a + uint32(n)*f) & accMask
		dst = dst[n:]
	}
	genPulseGo(dst, a, f, pw)
}

// genSawtoothGo writes len(dst) sawtooth samples of an accumulator that starts
// at a and grows by f per cycle. The first sample is after one step.
func genSawtoothGo(dst []uint16, a, f uint32) {
	i := 0
	for ; i+4 <= len(dst); i += 4 {
		d := dst[i : i+4 : i+4]
		a0 := (a + f) & accMask
		a1 := (a + 2*f) & accMask
		a2 := (a + 3*f) & accMask
		a = (a + 4*f) & accMask
		d[0], d[1], d[2], d[3] = uint16(a0>>12), uint16(a1>>12), uint16(a2>>12), uint16(a>>12)
	}
	for ; i < len(dst); i++ {
		a = (a + f) & accMask
		dst[i] = uint16(a >> 12)
	}
}

// triangle is the triangle waveform from the accumulator and the ring
// modulation source (0 without ring modulation).
func triangle(a, r uint32) uint16 {
	x := uint16(a>>12) & 0xfff
	if (a^r)&accMSB != 0 {
		x ^= 0xfff
	}
	return (x << 1) & 0xfff
}

// genTriangleGo is genSawtoothGo for the triangle waveform. r and rf are the
// accumulator and step of the ring modulation source, both 0 without ring
// modulation.
func genTriangleGo(dst []uint16, a, f, r, rf uint32) {
	i := 0
	for ; i+4 <= len(dst); i += 4 {
		d := dst[i : i+4 : i+4]
		a0, r0 := (a+f)&accMask, (r+rf)&accMask
		a1, r1 := (a+2*f)&accMask, (r+2*rf)&accMask
		a2, r2 := (a+3*f)&accMask, (r+3*rf)&accMask
		a, r = (a+4*f)&accMask, (r+4*rf)&accMask
		d[0], d[1], d[2], d[3] = triangle(a0, r0), triangle(a1, r1), triangle(a2, r2), triangle(a, r)
	}
	for ; i < len(dst); i++ {
		a, r = (a+f)&accMask, (r+rf)&accMask
		dst[i] = triangle(a, r)
	}
}

// pulse is the pulse waveform for width pw.
func pulse(a uint32, pw uint16) uint16 {
	if uint16(a>>12) >= pw {
		return 0xfff
	}
	return 0
}

// genPulseGo is genSawtoothGo for the pulse waveform with 12-bit width pw.
func genPulseGo(dst []uint16, a, f uint32, pw uint16) {
	i := 0
	for ; i+4 <= len(dst); i += 4 {
		d := dst[i : i+4 : i+4]
		a0 := (a + f) & accMask
		a1 := (a + 2*f) & accMask
		a2 := (a + 3*f) & accMask
		a = (a + 4*f) & accMask
		d[0], d[1], d[2], d[3] = pulse(a0, pw), pulse(a1, pw), pulse(a2, pw), pulse(a, pw)
	}
	for ; i < len(dst); i++ {
		a = (a + f) & accMask
		dst[i] = pulse(a, pw)
	}
}

// genNoise writes the noise waveform of v for len(dst) cycles. It is
// constant between register shifts. The register shifts two clocks after the
// clock bit of the accumulator rises, so the first two samples may take the
// edges of the clocks before the run. While test is held the refill has
// finished (see horizonOf) and the waveform is constant.
func (c *Chip) genNoise(dst []uint16, v *voice, f uint32) {
	k := len(dst)
	l := c.lfsrNow(v)
	cur := noiseOut(l)
	q := 0
	shift := func(idx int) {
		fill16(dst[q:idx], cur)
		q = idx
		l = lfsrNext(l)
		cur = noiseOut(l)
	}
	if rising(v.prev2, v.prev) {
		shift(0)
	}
	if k >= 2 && rising(v.prev, v.acc) {
		shift(1)
	}
	if f != 0 {
		a := v.acc
		p := 0
		for {
			t := int(crossIn(a, f, noiseClk))
			p += t
			if p+1 >= k { // the shift is visible after clock p+2
				break
			}
			shift(p + 1)
			a = (a + uint32(t)*f) & accMask
		}
	}
	fill16(dst[q:], cur)
}

// fill writes the envelope level after each of the next k cycles to dst and
// advances the envelope by k cycles.
func (e *envelope) fill(dst []uint8, k int) {
	pos := 0
	for pos < k {
		if e.decNext {
			e.applyDec()
		}
		rem := k - pos
		if e.frozen() {
			fill8(dst[pos:k], e.level)
			e.advance(uint64(rem))
			return
		}
		d := e.toTick()
		if uint64(rem) < d {
			fill8(dst[pos:k], e.level)
			e.advance(uint64(rem))
			return
		}
		fill8(dst[pos:pos+int(d)-1], e.level)
		e.advance(d)
		dst[pos+int(d)-1] = e.level
		pos += int(d)
	}
}

// genCombinedNoise is genWave for a noise waveform combined with others. It
// steps the voice one cycle at a time, with the same order of events as
// [Chip.step]: test count or accumulator, noise clock, write-back, then the
// sample from the written-back register. It leaves the new register in the
// voice and does not touch the accumulator or the test count.
func (c *Chip) genCombinedNoise(i, pos, k int) {
	v := &c.v[i]
	dst := c.scr.wave[i][pos : pos+k]
	sel := v.ctrl >> 4
	test := v.ctrl&ctrlTest != 0
	a, f, l := v.acc, v.accFreq(), c.lfsrNow(v)
	p2, p1 := v.prev2, v.prev
	var r, rf uint32
	if sel&SelTriangle != 0 && v.ctrl&ctrlRing != 0 {
		r, rf = c.ringSource(i)
	}
	for t := range dst {
		ap, rp := a, r
		if rising(p2, p1) {
			l = lfsrNext(l)
		}
		p2, p1 = p1, a
		if test {
			a = 0
		} else {
			a = (a + f) & accMask
		}
		r = (r + rf) & accMask
		ta, tr := a, r
		if c.model == Model8580 {
			ta, tr = ap, rp
		}
		var w Waves
		if sel&SelTriangle != 0 {
			x := uint16(ta>>12) & 0xfff
			if (ta^tr)&accMSB != 0 {
				x ^= 0xfff
			}
			w.Triangle = (x << 1) & 0xfff
		}
		if sel&SelSawtooth != 0 {
			w.Sawtooth = uint16(ta >> 12)
		}
		if sel&SelPulse != 0 && (test || uint16(ap>>12) >= v.pw) {
			w.Pulse = 0xfff
		}
		w.Noise = noiseOut(l)
		out := c.combine(c.model, sel, w) & 0xfff
		l = pullLow(l, out)
		if !c.andCombine {
			// The AND of the written-back register is the same value.
			w.Noise = noiseOut(l)
			out = c.combine(c.model, sel, w) & 0xfff
		}
		dst[t] = out
	}
	v.lfsr = l
}

// genFittedNoise is genCombinedNoise for [CombineFitted]. The sample of a
// cycle is the output for the register as clocked. The output then pulls the
// register down at the start of the next cycle, as [Chip.step] does. The
// last pull is left pending in the voice.
func (c *Chip) genFittedNoise(i, pos, k int) {
	v := &c.v[i]
	dst := c.scr.wave[i][pos : pos+k]
	sel := v.ctrl >> 4
	tbl := c.fit[sel&15]
	test := v.ctrl&ctrlTest != 0
	a, f, l := v.acc, v.accFreq(), c.lfsrNow(v)
	p2, p1 := v.prev2, v.prev
	var r, rf uint32
	if sel&SelTriangle != 0 && v.ctrl&ctrlRing != 0 {
		r, rf = c.ringSource(i)
	}
	var out, pullv uint16 // the output and the value that pulls the register
	for t := 0; t < len(dst); t++ {
		if t > 0 {
			l = pullLow(l, pullv)
		}
		if !test && l&noiseTapMask == 0 && !rising(p2, p1) && !rising(p1, a) {
			// With no tap bit set every output is 0 and stays so until
			// the next register clock, which comes two clocks after the
			// clock bit rises: skip the cycles before it.
			n := len(dst) - t
			if f != 0 {
				n = min(n, int(crossIn(a, f, noiseClk)))
			}
			if n > 0 {
				clear(dst[t : t+n])
				if n >= 2 {
					p2, p1 = (a+uint32(n-2)*f)&accMask, (a+uint32(n-1)*f)&accMask
				} else {
					p2, p1 = p1, a
				}
				a = (a + uint32(n)*f) & accMask
				r = (r + uint32(n)*rf) & accMask
				t += n - 1
				pullv = 0
				continue
			}
		}
		ap, rp := a, r
		if rising(p2, p1) {
			l = lfsrNext(l)
		}
		p2, p1 = p1, a
		if test {
			a = 0
		} else {
			a = (a + f) & accMask
		}
		r = (r + rf) & accMask
		ta, tr := a, r
		if c.model == Model8580 {
			ta, tr = ap, rp
		}
		var w Waves
		if sel&SelTriangle != 0 {
			x := uint16(ta>>12) & 0xfff
			if (ta^tr)&accMSB != 0 {
				x ^= 0xfff
			}
			w.Triangle = (x << 1) & 0xfff
		}
		if sel&SelSawtooth != 0 {
			w.Sawtooth = uint16(ta >> 12)
		}
		if sel&SelPulse != 0 && (test || uint16(ap>>12) >= v.pw) {
			w.Pulse = 0xfff
		}
		w.Noise = noiseOut(l)
		out = fitInput(sel, w)
		if tbl != nil {
			out = tbl[out]
		}
		dst[t] = out
		pullv = out
		if c.model == Model8580 {
			// The pull comes from the waveforms one clock ahead of the
			// registered output.
			w.Triangle, w.Sawtooth, w.Pulse = 0, 0, 0
			if sel&SelTriangle != 0 {
				x := uint16(a>>12) & 0xfff
				if (a^r)&accMSB != 0 {
					x ^= 0xfff
				}
				w.Triangle = (x << 1) & 0xfff
			}
			if sel&SelSawtooth != 0 {
				w.Sawtooth = uint16(a >> 12)
			}
			if sel&SelPulse != 0 && (test || uint16(a>>12) >= v.pw) {
				w.Pulse = 0xfff
			}
			pullv = fitInput(sel, w)
			if tbl != nil {
				pullv = tbl[pullv]
			}
		}
	}
	v.lfsr = l
	v.pullOut, v.pullPend = pullv, true
	c.pend = true
}

// genAndNoise is genCombinedNoise for [CombineAND]. The other waveforms are
// generated as arrays and ANDed. The noise bits can only fall: the
// write-back clears the register bits that the output has clear, so the
// noise term after a cycle equals that cycle's output, and the output is a
// running AND of the other waveforms until the next noise clock or test
// refill, which load a new register.
func (c *Chip) genAndNoise(i, pos, k int) {
	s := c.scr
	v := &c.v[i]
	dst := s.wave[i][pos : pos+k]
	sel := v.ctrl >> 4
	test := v.ctrl&ctrlTest != 0
	a, f := v.acc, v.accFreq()
	var tri, saw, pul []uint16
	if sel&SelTriangle != 0 {
		tri = s.tri[pos : pos+k]
		var r, rf uint32
		if v.ctrl&ctrlRing != 0 {
			r, rf = c.ringSource(i)
		}
		genTriangle(tri, c.regStart(a, f), f, c.regStart(r, rf), rf)
	}
	if sel&SelSawtooth != 0 {
		saw = s.saw[pos : pos+k]
		genSawtooth(saw, c.regStart(a, f), f)
	}
	if sel&SelPulse != 0 {
		pul = s.pul[pos : pos+k]
		if test {
			fill16(pul, 0xfff)
		} else {
			genPulse(pul, (a-f)&accMask, f, v.pw)
		}
	}
	andWaves(dst, tri, saw, pul, nil)

	l := c.lfsrNow(v)
	nz := noiseOut(l)
	// run ANDs the other waveforms into nz from sample p up to sample e
	// and stores them.
	run := func(p, e int) {
		for t := p; t < e; t++ {
			nz &= dst[t]
			dst[t] = nz
		}
	}
	// reload moves the register to its new value.
	reload := func(next func(uint32) uint32) {
		l = next(pullLow(l, nz))
		nz = noiseOut(l)
	}
	q := 0
	shift := func(idx int) {
		run(q, idx)
		reload(lfsrNext)
		q = idx
	}
	if rising(v.prev2, v.prev) {
		shift(0)
	}
	if k >= 2 && rising(v.prev, v.acc) {
		shift(1)
	}
	if f != 0 {
		p := 0
		for {
			t := int(crossIn(a, f, noiseClk))
			p += t
			if p+1 >= k {
				break
			}
			shift(p + 1)
			a = (a + uint32(t)*f) & accMask
		}
	}
	run(q, k)
	v.lfsr = pullLow(l, nz)
}
