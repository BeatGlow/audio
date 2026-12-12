package audio

import (
	"math"
	"math/big"
	"slices"
)

// The chain engine places every input sample into an output accumulator as a
// scaled copy of a band-limited kernel, so segments of different rates and
// offsets superpose exactly. Sources: J. O. Smith, "Digital Audio Resampling
// Home Page", CCRMA (band-limited interpolation y(t) = sum_n x(n)
// h(t - nT)); R. E. Crochiere and L. R. Rabiner, "Multirate Digital Signal
// Processing", Prentice Hall, 1983; F. J. Harris, "On the Use of Windows for
// Harmonic Analysis with the Discrete Fourier Transform", Proc. IEEE 66(1),
// 1978 (Blackman window).

const (
	// chainBlockFrames is the number of frames read from a source at once.
	chainBlockFrames = 1024
	// chainMinRateHz is the lowest rate that takes part in resampling.
	chainMinRateHz = 8000
	// chainTablePhases is the number of regular phases of an interpolated
	// kernel table.
	chainTablePhases = 512
	// chainTableLimit bounds the size of an exact kernel table, in weights.
	chainTableLimit = 1 << 20
	// chainIdentity is the kernel key of a segment that needs no resampling.
	// It sorts above every real cutoff.
	chainIdentity = math.MaxInt
)

// chainWmax is the kernel width in seconds at the lowest supported rate.
var chainWmax = chainKernelFor(chainMinRateHz).w

// chainKernel is a Blackman-windowed sinc, or the identity.
type chainKernel struct {
	lower int     // min(input rate, output rate), or chainIdentity
	fc    float64 // cutoff in Hz
	w     float64 // support in seconds
}

func chainKernelFor(lower int) chainKernel {
	// Same design as ResampleSource: keep 20 kHz at 44.1 kHz and scale the
	// passband at other rates.
	passband := lower/441*200 + lower%441*200/441
	half := float64(lower) / 2
	return chainKernel{
		lower: lower,
		fc:    (half + float64(passband)) / 2,
		w:     6 / (half - float64(passband)),
	}
}

func newChainKernel(inputHz, outputHz int) chainKernel {
	if inputHz == outputHz {
		return chainKernel{lower: chainIdentity}
	}
	return chainKernelFor(min(inputHz, outputHz))
}

// value is h(tau) = 2 fc sinc(2 fc tau) blackman(tau/W + 1/2) for |tau| < W/2.
func (k chainKernel) value(tau float64) float64 {
	if math.Abs(tau) >= k.w/2 {
		return 0
	}
	x := 2 * k.fc * tau
	sinc := 1.0
	if x != 0 {
		sinc = math.Sin(math.Pi*x) / (math.Pi * x)
	}
	u := tau/k.w + 0.5
	window := 0.42 - 0.5*math.Cos(2*math.Pi*u) + 0.08*math.Cos(4*math.Pi*u)
	return 2 * k.fc * sinc * window
}

// chainWalker steps through the output-grid positions p_n of a segment's
// samples without accumulating error. p_n = ip0 + frac0 + n*ro/ri, with the
// integer part of n*ro/ri and its remainder kept exactly.
type chainWalker struct {
	ri     int64
	ip0    int64
	frac0  float64
	q, m   int64
	dq, dm int64
}

func newChainWalker(inputHz, outputHz int, p0 *big.Rat) chainWalker {
	ip := ratFloor(p0)
	frac, _ := new(big.Rat).Sub(p0, new(big.Rat).SetInt64(ip)).Float64()
	ri, ro := int64(inputHz), int64(outputHz)
	return chainWalker{ri: ri, ip0: ip, frac0: frac, dq: ro / ri, dm: ro % ri}
}

// peek returns floor(p_n) and frac(p_n) for the current sample.
func (w *chainWalker) peek() (int64, float64) {
	f := w.frac0 + float64(w.m)/float64(w.ri)
	k := w.ip0 + w.q
	if f >= 1 {
		f--
		k++
	}
	return k, f
}

func (w *chainWalker) next() {
	w.q += w.dq
	w.m += w.dm
	if w.m >= w.ri {
		w.m -= w.ri
		w.q++
	}
}

// chainTable holds kernel weights per phase. Exact tables have one row per
// distinct phase; interpolated tables have regular phases.
type chainTable struct {
	taps     int
	lo       int // offset of the first tap from floor(p)
	d        int
	interp   bool
	identity bool
	rows     []float64
}

var chainIdentityTable = &chainTable{taps: 1, d: 1, identity: true, rows: []float64{1}}

func newChainTable(k chainKernel, inputHz, outputHz int, w chainWalker) *chainTable {
	if k.lower == chainIdentity {
		return chainIdentityTable
	}
	c := max(1, int(math.Ceil(k.w*float64(outputHz)/2)))
	t := &chainTable{taps: 2 * c, lo: 1 - c}
	t.d = inputHz / chainGCD(inputHz, outputHz)
	scale := 1 / float64(inputHz)
	fill := func(row []float64, f float64) {
		for i := range row {
			row[i] = k.value((float64(t.lo+i)-f)/float64(outputHz)) * scale
		}
	}
	if t.d <= chainTableLimit/t.taps {
		t.rows = make([]float64, t.d*t.taps)
		for r := range t.d {
			_, f := w.peek()
			fill(t.rows[r*t.taps:(r+1)*t.taps], f)
			w.next()
		}
		return t
	}
	t.interp = true
	t.rows = make([]float64, (chainTablePhases+1)*t.taps)
	for i := 0; i <= chainTablePhases; i++ {
		fill(t.rows[i*t.taps:(i+1)*t.taps], float64(i)/chainTablePhases)
	}
	return t
}

func (t *chainTable) weights(row int, f float64, tmp []float64) []float64 {
	if !t.interp {
		if t.d == 1 {
			row = 0
		}
		return t.rows[row*t.taps : (row+1)*t.taps]
	}
	x := f * chainTablePhases
	i := int(x)
	a := x - float64(i)
	r0 := t.rows[i*t.taps : (i+1)*t.taps]
	r1 := t.rows[(i+1)*t.taps : (i+2)*t.taps]
	out := tmp[:t.taps]
	for j := range out {
		out[j] = r0[j] + a*(r1[j]-r0[j])
	}
	return out
}

func chainGCD(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// ratFloor returns floor(r).
func ratFloor(r *big.Rat) int64 {
	return new(big.Int).Div(r.Num(), r.Denom()).Int64()
}

// ratCeil returns ceil(r).
func ratCeil(r *big.Rat) int64 {
	return -ratFloor(new(big.Rat).Neg(r))
}

// chainAccum is a window of output frames in float64, in code units.
type chainAccum struct {
	planes [][]float64
	head   int
	base   int64 // output frame at index head
}

func newChainAccum(channels int, base int64) *chainAccum {
	a := &chainAccum{planes: make([][]float64, channels), base: base}
	for ch := range a.planes {
		a.planes[ch] = make([]float64, 4096)
	}
	return a
}

// reserve makes frames k..k+n-1 addressable and returns the index of frame
// k in every plane. Cells past the written extent are zero.
func (a *chainAccum) reserve(k int64, n int) int {
	rel := int(k - a.base)
	need := a.head + rel + n
	if need > len(a.planes[0]) {
		if a.head > 0 {
			for _, p := range a.planes {
				copy(p, p[a.head:])
				clear(p[len(p)-a.head:])
			}
			a.head = 0
			need = rel + n
		}
		if need > len(a.planes[0]) {
			size := max(need, 2*len(a.planes[0]))
			for ch, p := range a.planes {
				grown := make([]float64, size)
				copy(grown, p)
				a.planes[ch] = grown
			}
		}
	}
	return a.head + rel
}

// advance drops the first n frames.
func (a *chainAccum) advance(n int) {
	for _, p := range a.planes {
		clear(p[a.head : a.head+n])
	}
	a.head += n
	a.base += int64(n)
}

type chainSegment[T Sample] struct {
	src    Source[T]
	rate   int
	index  int
	s      *big.Rat // start time in seconds
	bound  int64    // boundary frame, epoch-local
	own    chainKernel
	w0     chainWalker
	walker chainWalker
	row, d int
	tables map[int]*chainTable
	acc    *chainAccum

	nRead, nScat int64
	pend         [][]float64 // read but not yet scattered
	hold         int         // samples kept unscattered until EOF
	eof          bool
	failed       error
	zeros        int

	// Junction ramps. startK and endK are the kernels the samples near the
	// start and end blend toward.
	startK, endK *chainKernel
	rampS        int64

	// Crossfade envelopes on output frames.
	hasIn, hasOut                    bool
	inStart, inLen, outStart, outLen int64
	inFade, outFade                  []float64
}

func (s *chainSegment[T]) table(k chainKernel, ro int) *chainTable {
	if t, ok := s.tables[k.lower]; ok {
		return t
	}
	t := newChainTable(k, s.rate, ro, s.w0)
	if s.tables == nil {
		s.tables = make(map[int]*chainTable)
	}
	s.tables[k.lower] = t
	return t
}

func (s *chainSegment[T]) gain(k int64) float64 {
	g := 1.0
	if s.hasIn {
		if k < s.inStart {
			return 0
		}
		if j := k - s.inStart; j < s.inLen {
			g = s.inFade[j]
		}
	}
	if s.hasOut {
		if k >= s.outStart+s.outLen {
			return 0
		}
		if j := k - s.outStart; j >= 0 {
			g *= s.outFade[s.outLen-1-j]
		}
	}
	return g
}

type chainEngine[T Sample] struct {
	format        Format
	channels      int
	ro            int
	integer       bool
	scale, center float64
	fixed         bool
	cf            int
	hold          bool
	back          int64

	base      int64 // next output frame to emit, epoch-local
	epochBase int64 // frames delivered before this epoch
	cur       *chainSegment[T]
	active    []*chainSegment[T] // crossfade mode only
	acc       *chainAccum        // gapless mode only
	mix       [][]float64
	gains     []float64
	tmp       []float64

	final, changing bool
	endFrame        int64

	raw       Buffer[T]
	fadeM     int
	fadeTable []float64
}

// reset starts an epoch with the given output format.
func (e *chainEngine[T]) reset(format Format, epochBase int64) {
	e.format = format.Clone()
	e.channels = len(format.Layout)
	e.ro = format.RateHz
	e.integer = format.Encoding.Kind != FloatPCM
	e.center, e.scale = 0, 1
	if e.integer {
		e.center, e.scale = pcmLevel(format.Encoding)
	}
	e.hold = e.fixed && e.cf == 0
	e.back = 0
	if e.fixed {
		e.back = max(0, int64(math.Ceil(chainWmax*float64(e.ro)/2))-1)
	}
	e.base, e.epochBase = 0, epochBase
	e.cur, e.active = nil, nil
	e.acc = nil
	if e.cf == 0 {
		e.acc = newChainAccum(e.channels, 0)
	}
	e.final, e.changing, e.endFrame = false, false, 0
	if len(e.raw) != e.channels {
		e.raw = NewBuffer[T](e.channels, chainBlockFrames)
	}
	e.mix = make([][]float64, e.channels)
}

// newSegment creates a segment whose start time is s seconds. A segment at
// the output rate is moved to the nearest whole output frame.
func (e *chainEngine[T]) newSegment(src Source[T], rate int, s *big.Rat) *chainSegment[T] {
	ro := int64(e.ro)
	if rate == e.ro {
		x := new(big.Rat).Mul(s, new(big.Rat).SetInt64(ro))
		x.Add(x, big.NewRat(1, 2))
		s = big.NewRat(ratFloor(x), ro)
	}
	sro := new(big.Rat).Mul(s, new(big.Rat).SetInt64(ro))
	bound := ratCeil(new(big.Rat).Sub(sro, big.NewRat(1, 2)))
	p0 := new(big.Rat).Add(sro, big.NewRat(ro, 2*int64(rate)))
	p0.Sub(p0, big.NewRat(1, 2))
	w := newChainWalker(rate, e.ro, p0)
	seg := &chainSegment[T]{
		src:    src,
		rate:   rate,
		s:      s,
		bound:  bound,
		own:    newChainKernel(rate, e.ro),
		w0:     w,
		walker: w,
		d:      rate / chainGCD(rate, e.ro),
		pend:   make([][]float64, e.channels),
	}
	if e.hold {
		seg.hold = int(math.Ceil(1.5*chainWmax*float64(rate))) + 2
	}
	if e.cf == 0 {
		seg.acc = e.acc
	} else {
		seg.acc = newChainAccum(e.channels, e.base)
		e.active = append(e.active, seg)
	}
	return seg
}

// endTime returns the end time of a segment whose length is known.
func (s *chainSegment[T]) endTime() *big.Rat {
	return new(big.Rat).Add(s.s, big.NewRat(s.nRead, int64(s.rate)))
}

// endFrameOf returns ceil(T*Ro - 1/2) for an end time T.
func (e *chainEngine[T]) endFrameOf(t *big.Rat) int64 {
	x := new(big.Rat).Mul(t, new(big.Rat).SetInt64(int64(e.ro)))
	return ratCeil(x.Sub(x, big.NewRat(1, 2)))
}

// join starts the segment that follows prev, whose length is known.
func (e *chainEngine[T]) join(src Source[T], rate int, prev *chainSegment[T]) *chainSegment[T] {
	end := prev.endTime()
	if e.cf == 0 {
		seg := e.newSegment(src, rate, end)
		chainJunction(prev, seg)
		e.flush(prev)
		e.cur = seg
		return seg
	}
	ke := e.endFrameOf(end)
	m := min(int64(e.cf), max(0, ke-prev.bound))
	seg := e.newSegment(src, rate, big.NewRat(ke-m, int64(e.ro)))
	fade := e.fade(int(m))
	prev.hasOut, prev.outStart, prev.outLen, prev.outFade = true, ke-m, m, fade
	seg.hasIn, seg.inStart, seg.inLen, seg.inFade = true, ke-m, m, fade
	e.flush(prev)
	e.cur = seg
	return seg
}

// finish ends the chain after prev.
func (e *chainEngine[T]) finish(prev *chainSegment[T]) {
	e.endFrame = max(e.endFrameOf(prev.endTime()), e.base)
	e.flush(prev)
	e.final = true
}

// change ends the epoch after prev.
func (e *chainEngine[T]) change(prev *chainSegment[T]) {
	e.endFrame = max(e.endFrameOf(prev.endTime()), e.base)
	e.flush(prev)
	e.changing = true
}

func (e *chainEngine[T]) fade(m int) []float64 {
	if e.fadeM == m && e.fadeTable != nil {
		return e.fadeTable
	}
	e.fadeM, e.fadeTable = m, chainFade(m)
	return e.fadeTable
}

// chainFade returns sin(pi/2 (j + 1/2)/m) for j < m. The gain of an incoming
// source is entry j, and the gain of an outgoing source is entry m-1-j, which
// equals cos(pi/2 (j + 1/2)/m).
func chainFade(m int) []float64 {
	t := make([]float64, m)
	for j := range t {
		t[j] = math.Sin(math.Pi / 2 * (float64(j) + 0.5) / float64(m))
	}
	return t
}

// chainJunction selects the shared kernel for the cut between a and b. The
// side whose own kernel has the higher cutoff blends toward it.
func chainJunction[T Sample](a, b *chainSegment[T]) {
	if a.own.lower == b.own.lower {
		return
	}
	kj := a.own
	if b.own.lower < kj.lower {
		kj = b.own
	}
	if a.own.lower != kj.lower {
		a.endK = &kj
	}
	if b.own.lower != kj.lower {
		b.startK = &kj
		b.rampS = int64(math.Ceil(1.5*kj.w*float64(b.rate) - 0.5))
	}
}

// chainBeta is the weight of the junction kernel at distance d seconds from
// the cut, for a kernel of support w.
func chainBeta(d, w float64) float64 {
	switch {
	case d <= w/2:
		return 1
	case d < 1.5*w:
		return (1 + math.Cos(math.Pi*(d-w/2)/w)) / 2
	}
	return 0
}

// flush scatters every sample still held back. The length of seg is known.
func (e *chainEngine[T]) flush(seg *chainSegment[T]) {
	e.scatter(seg, len(seg.pend[0]), true)
}

// scatter adds the first count pending samples of seg to the accumulator.
func (e *chainEngine[T]) scatter(seg *chainSegment[T], count int, ended bool) {
	if count <= 0 {
		return
	}
	endFrom := int64(math.MaxInt64)
	if ended && seg.endK != nil {
		endFrom = int64(math.Floor(float64(seg.nRead)-0.5-1.5*seg.endK.w*float64(seg.rate))) - 1
	}
	ri := float64(seg.rate)
	for i := 0; i < count; {
		n := seg.nScat
		inRamp := seg.startK != nil && n < seg.rampS || n >= endFrom
		if !inRamp && seg.own.lower == chainIdentity {
			run := count - i
			if endFrom != math.MaxInt64 {
				run = int(min(int64(run), endFrom-n))
			}
			e.addRun(seg, i, run)
			i += run
			continue
		}
		own, bs, be := 1.0, 0.0, 0.0
		if inRamp {
			if seg.startK != nil && n < seg.rampS {
				bs = chainBeta((float64(n)+0.5)/ri, seg.startK.w)
			}
			if n >= endFrom {
				be = chainBeta((float64(seg.nRead-n)-0.5)/ri, seg.endK.w)
			}
			if sum := bs + be; sum > 1 {
				bs, be = bs/sum, be/sum
			}
			own = 1 - bs - be
		}
		k, f := seg.walker.peek()
		if own > 0 {
			e.addKernel(seg, seg.table(seg.own, e.ro), k, f, i, own)
		}
		if bs > 0 {
			e.addKernel(seg, seg.table(*seg.startK, e.ro), k, f, i, bs)
		}
		if be > 0 {
			e.addKernel(seg, seg.table(*seg.endK, e.ro), k, f, i, be)
		}
		seg.advance(1)
		i++
	}
	for ch, p := range seg.pend {
		seg.pend[ch] = p[:copy(p, p[count:])]
	}
}

// advance steps the segment past n samples.
func (s *chainSegment[T]) advance(n int) {
	if s.own.lower == chainIdentity {
		s.walker.q += int64(n)
		s.nScat += int64(n)
		return
	}
	for range n {
		s.walker.next()
		s.row++
		if s.row == s.d {
			s.row = 0
		}
	}
	s.nScat += int64(n)
}

// addRun adds run samples of an identity segment, starting at pending index
// i, to consecutive output frames.
func (e *chainEngine[T]) addRun(seg *chainSegment[T], i, run int) {
	k, _ := seg.walker.peek()
	a := seg.acc
	skip := 0
	if k < a.base {
		skip = int(min(a.base-k, int64(run)))
	}
	if skip < run {
		idx := a.reserve(k+int64(skip), run-skip)
		for ch, p := range seg.pend {
			dst := a.planes[ch][idx : idx+run-skip]
			for j, x := range p[i+skip : i+run] {
				dst[j] += x
			}
		}
	}
	seg.advance(run)
}

// addKernel adds sample i of seg, scaled by weight, around frame k.
func (e *chainEngine[T]) addKernel(seg *chainSegment[T], t *chainTable, k int64, f float64, i int, weight float64) {
	if t.interp && len(e.tmp) < t.taps {
		e.tmp = make([]float64, t.taps)
	}
	ws := t.weights(seg.row, f, e.tmp)
	k0 := k + int64(t.lo)
	a := seg.acc
	if k0 < a.base {
		skip := int(a.base - k0)
		if skip >= len(ws) {
			return
		}
		ws = ws[skip:]
		k0 = a.base
	}
	idx := a.reserve(k0, len(ws))
	for ch, p := range seg.pend {
		x := p[i] * weight
		dst := a.planes[ch][idx : idx+len(ws)]
		for j, w := range ws {
			dst[j] += x * w
		}
	}
}

// ready returns the number of output frames, from the next one to emit, that
// no later input can change.
func (e *chainEngine[T]) ready() int64 {
	var h int64
	switch {
	case e.final || e.changing:
		h = e.endFrame
	case e.cur == nil:
		return 0
	default:
		k, _ := e.cur.walker.peek()
		h = k - e.back
		if e.cf > 0 {
			// The segment may end anywhere after the samples read so far, and
			// the next one then starts up to cf frames earlier.
			lead := int64(math.Ceil(float64(e.ro) / float64(2*e.cur.rate)))
			h = min(h, k-lead-int64(e.cf))
		}
	}
	return max(0, h-e.base)
}

// emit converts n ready frames into dst starting at frame at, and drops them.
func (e *chainEngine[T]) emit(dst Buffer[T], at, n int) {
	if e.cf == 0 {
		idx := e.acc.reserve(e.base, n)
		for ch, plane := range dst {
			e.convert(plane[at:at+n], e.acc.planes[ch][idx:idx+n])
		}
		e.acc.advance(n)
		e.base += int64(n)
		return
	}
	for ch := range e.mix {
		e.mix[ch] = slices.Grow(e.mix[ch][:0], n)[:n]
		clear(e.mix[ch])
	}
	e.gains = slices.Grow(e.gains[:0], n)[:n]
	for _, seg := range e.active {
		for i := range e.gains {
			e.gains[i] = seg.gain(e.base + int64(i))
		}
		idx := seg.acc.reserve(e.base, n)
		for ch, m := range e.mix {
			src := seg.acc.planes[ch][idx : idx+n]
			for i, g := range e.gains {
				m[i] += g * src[i]
			}
		}
	}
	for ch, plane := range dst {
		e.convert(plane[at:at+n], e.mix[ch])
	}
	e.base += int64(n)
	for _, seg := range e.active {
		seg.acc.advance(n)
	}
	e.active = slices.DeleteFunc(e.active, func(s *chainSegment[T]) bool {
		return s.hasOut && s.outStart+s.outLen <= e.base
	})
}

func (e *chainEngine[T]) convert(dst []T, src []float64) {
	if e.integer {
		for i, v := range src {
			dst[i] = T(roundPCM(v, e.scale, e.center))
		}
		return
	}
	for i, v := range src {
		dst[i] = T(v)
	}
}
