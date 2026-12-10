package tta

// Per-channel state of a frame. Every frame starts from zero.

// Rice state: two adaptive parameters. k0 codes values below 1<<k0 and k1
// codes the excess of larger values. Each tracks a running sum that decays
// by a sixteenth per value; the parameter moves when the sum leaves the
// range 16<<k to 16<<(k+1).
type rice struct {
	k0, k1     uint32
	sum0, sum1 uint32
}

func (r *rice) init() {
	*r = rice{k0: 10, k1: 10, sum0: 16 << 10, sum1: 16 << 10}
}

// limits[k] is 16<<k, saturating at 1<<31, the sum at which a parameter
// moves.
var limits = func() (t [32]uint32) {
	for k := range t {
		t[k] = uint32(min(uint64(16)<<k, 1<<31))
	}
	return t
}()

// adapt moves a parameter after its sum changed.
func adapt(k, sum uint32) uint32 {
	if k > 0 && sum < limits[k&31] {
		return k - 1
	}
	if k < 30 && sum > limits[(k+1)&31] {
		return k + 1
	}
	return k
}

// Filter parameters: the order is 8 and the shift depends on the sample
// width in bytes.
const filterOrder = 8

var filterShift = [...]uint{1: 10, 2: 9, 3: 10}

// filter is a sign-sign LMS adaptive filter on the output of the
// predictor. dl holds the last input and its first three differences at the
// top, older inputs below; dx holds the signs of the inputs scaled by 1, 2,
// 2 and 4 for the newest ones.
type filter struct {
	shift uint
	round int32
	err   int32
	qm    [filterOrder]int32
	dx    [filterOrder]int32
	dl    [filterOrder]int32
}

func (f *filter) init(bytes int) {
	*f = filter{}
	f.shift = filterShift[bytes]
	f.round = 1 << (f.shift - 1)
}

// predict updates the weights with the sign of the last error and returns
// the prediction.
func (f *filter) predict() int32 {
	qm, dx, dl := &f.qm, &f.dx, &f.dl
	switch {
	case f.err < 0:
		qm[0] -= dx[0]
		qm[1] -= dx[1]
		qm[2] -= dx[2]
		qm[3] -= dx[3]
		qm[4] -= dx[4]
		qm[5] -= dx[5]
		qm[6] -= dx[6]
		qm[7] -= dx[7]
	case f.err > 0:
		qm[0] += dx[0]
		qm[1] += dx[1]
		qm[2] += dx[2]
		qm[3] += dx[3]
		qm[4] += dx[4]
		qm[5] += dx[5]
		qm[6] += dx[6]
		qm[7] += dx[7]
	}
	return f.round + dl[0]*qm[0] + dl[1]*qm[1] + dl[2]*qm[2] + dl[3]*qm[3] +
		dl[4]*qm[4] + dl[5]*qm[5] + dl[6]*qm[6] + dl[7]*qm[7]
}

// push records the new input v.
func (f *filter) push(v int32) {
	dl, dx := &f.dl, &f.dx
	dx[0], dx[1], dx[2], dx[3] = dx[1], dx[2], dx[3], dx[4]
	dx[4] = dl[4]>>30 | 1
	dx[5] = (dl[5]>>30 | 1) << 1
	dx[6] = (dl[6]>>30 | 1) << 1
	dx[7] = (dl[7]>>30 | 1) << 2
	d6 := v - dl[7]
	d5 := d6 - dl[6]
	d4 := d5 - dl[5]
	dl[0], dl[1], dl[2], dl[3] = dl[1], dl[2], dl[3], dl[4]
	dl[4], dl[5], dl[6], dl[7] = d4, d5, d6, v
}

// decode turns a residual into the filter's input value.
func (f *filter) decode(res int32) int32 {
	sum := f.predict()
	f.err = res
	v := res + sum>>f.shift
	f.push(v)
	return v
}

// encode turns a value into the residual.
func (f *filter) encode(v int32) int32 {
	sum := f.predict()
	res := v - sum>>f.shift
	f.err = res
	f.push(v)
	return res
}

// Fixed first-order predictor: the prediction is the previous value times
// (2^k-1)/2^k. k is 4 for 8-bit samples and 5 for 16 and 24 bits.
func predictorShift(bytes int) uint {
	if bytes == 1 {
		return 4
	}
	return 5
}

func pred(x int32, k uint) int32 { return int32((int64(x)<<k - int64(x))) >> k }

// channel is the whole state of one channel.
type channel struct {
	rice rice
	flt  filter
	last int32 // Previous value of the predictor stage.
}

func (c *channel) init(bytes int) {
	c.rice.init()
	c.flt.init(bytes)
	c.last = 0
}

// fold maps a signed residual to an unsigned value: 0, 1, -1, 2, -2 ...
func fold(v int32) uint32 {
	n := -v
	return uint32(n<<1 ^ n>>31)
}

// unfold is the inverse of fold.
func unfold(u uint32) int32 {
	return 1 + (int32(u>>1) ^ (int32(u&1) - 1))
}
