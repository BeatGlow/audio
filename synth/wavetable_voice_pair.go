package synth

import "math"

// gen interpolates the next len(out) samples into out, before the filter and
// the gains. It reports how many it wrote; fewer than len(out) means the
// sample ended with the last one written. It advances phase and inc.
func (v *wtVoice) gen(out []float32) int {
	data := v.data
	phase, inc, dinc := v.phase, v.inc, v.dinc
	looping := v.looping
	loopEnd, loopLen, end, safeEnd := v.loopEnd, float64(v.loopLen), v.end, v.safeEnd
	for i := range out {
		ip := int(phase)
		f := float32(phase - float64(ip))
		var y0, y1, y2, y3 float32
		if ip >= 1 && ip+2 < safeEnd {
			w := data[ip-1 : ip+3 : ip+3]
			y0, y1, y2, y3 = w[0], w[1], w[2], w[3]
		} else {
			y0, y1, y2, y3 = v.at(ip-1), v.at(ip), v.at(ip+1), v.at(ip+2)
		}
		// Catmull-Rom cubic between y1 and y2.
		out[i] = y1 + 0.5*f*(y2-y0+f*(2*y0-5*y1+4*y2-y3+f*(3*(y1-y2)+y3-y0)))
		phase += inc
		inc += dinc
		if looping {
			if phase >= loopEnd+loopLen {
				phase = loopEnd - loopLen + math.Mod(phase-loopEnd, loopLen)
			}
			if phase >= loopEnd {
				phase -= loopLen
			}
		} else if phase >= end {
			v.phase, v.inc = phase, inc
			return i + 1
		}
	}
	v.phase, v.inc = phase, inc
	return len(out)
}

// biquad filters out in place with the voice's ramping coefficients.
func (v *wtVoice) biquad(out []float32) {
	c0, c1, c2, c3, c4 := v.coef[0], v.coef[1], v.coef[2], v.coef[3], v.coef[4]
	d0, d1, d2, d3, d4 := v.dcoef[0], v.dcoef[1], v.dcoef[2], v.dcoef[3], v.dcoef[4]
	z1, z2 := v.z1, v.z2
	for i, s := range out {
		x := float64(s)
		y := c0*x + z1
		z1 = c1*x - c3*y + z2
		z2 = c2*x - c4*y
		out[i] = float32(y)
		c0 += d0
		c1 += d1
		c2 += d2
		c3 += d3
		c4 += d4
	}
	v.coef = [5]float64{c0, c1, c2, c3, c4}
	v.z1, v.z2 = z1, z2
}

// biquad2 filters a and b in place, interleaving the two dependency chains
// so that the CPU overlaps them. Each voice computes exactly what biquad
// would. len(a) must equal len(b).
func biquad2(va, vb *wtVoice, a, b []float32) {
	b = b[:len(a)]
	a0, a1, a2, a3, a4 := va.coef[0], va.coef[1], va.coef[2], va.coef[3], va.coef[4]
	da0, da1, da2, da3, da4 := va.dcoef[0], va.dcoef[1], va.dcoef[2], va.dcoef[3], va.dcoef[4]
	az1, az2 := va.z1, va.z2
	b0, b1, b2, b3, b4 := vb.coef[0], vb.coef[1], vb.coef[2], vb.coef[3], vb.coef[4]
	db0, db1, db2, db3, db4 := vb.dcoef[0], vb.dcoef[1], vb.dcoef[2], vb.dcoef[3], vb.dcoef[4]
	bz1, bz2 := vb.z1, vb.z2
	for i := range a {
		x := float64(a[i])
		y := a0*x + az1
		az1 = a1*x - a3*y + az2
		az2 = a2*x - a4*y
		a[i] = float32(y)
		a0 += da0
		a1 += da1
		a2 += da2
		a3 += da3
		a4 += da4
		u := float64(b[i])
		w := b0*u + bz1
		bz1 = b1*u - b3*w + bz2
		bz2 = b2*u - b4*w
		b[i] = float32(w)
		b0 += db0
		b1 += db1
		b2 += db2
		b3 += db3
		b4 += db4
	}
	va.coef = [5]float64{a0, a1, a2, a3, a4}
	va.z1, va.z2 = az1, az2
	vb.coef = [5]float64{b0, b1, b2, b3, b4}
	vb.z1, vb.z2 = bz1, bz2
}

// mix adds the filtered samples in out with the voice gains and sends.
func (v *wtVoice) mix(out, left, right, rev, cho []float32) {
	left, right = left[:len(out)], right[:len(out)]
	gl, gr, dgl, dgr := v.gl, v.gr, v.dgl, v.dgr
	if v.sending() {
		rev, cho = rev[:len(out)], cho[:len(out)]
		rs, cs, drs, dcs := v.rs, v.cs, v.drs, v.dcs
		for i, s := range out {
			// Unfused, as in render.
			left[i] += float32(gl * s)
			right[i] += float32(gr * s)
			m := 0.5 * (gl + gr) * s
			rev[i] += float32(m * rs)
			cho[i] += float32(m * cs)
			rs += drs
			cs += dcs
			gl += dgl
			gr += dgr
		}
		v.rs, v.cs = rs, cs
	} else {
		for i, s := range out {
			left[i] += float32(gl * s)
			right[i] += float32(gr * s)
			gl += dgl
			gr += dgr
		}
	}
	v.gl, v.gr = gl, gr
}

// renderPair renders two filtering voices as render would, one after the
// other, and reports whether each continues. Both filters run interleaved.
// len(left) must not exceed wtControl.
func renderPair(va, vb *wtVoice, left, right, rev, cho []float32) (bool, bool) {
	var ba, bb [wtControl]float32
	n := len(left)
	na := va.gen(ba[:n])
	nb := vb.gen(bb[:n])
	m := min(na, nb)
	biquad2(va, vb, ba[:m], bb[:m])
	if na > m {
		va.biquad(ba[m:na])
	}
	if nb > m {
		vb.biquad(bb[m:nb])
	}
	va.mix(ba[:na], left, right, rev, cho)
	vb.mix(bb[:nb], left, right, rev, cho)
	return na == n, nb == n
}
