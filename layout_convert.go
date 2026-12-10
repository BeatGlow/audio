package audio

import (
	"fmt"
	"math"
	"slices"
)

// ConvertLayout returns source mixed to the output layout with the Lo/Ro
// downmix of ETSI TS 102 366 clause 6.8, the AC-3 downmix also published as
// ATSC A/52. The rate and encoding stay the same.
//
// Both layouts must use the channel configurations of the AC-3 coding
// modes: mono or center alone, or left and right with an optional center,
// plus no surround, a single back center surround, or a back or side
// surround pair. Either may add one LFE channel. A layout may also carry both
// a back and a side pair, as 7.1 does. Other layouts, such as layouts with
// height channels, return [ErrFormat], unless the output has the same
// channels as the source in another order.
//
// A channel both layouts have keeps gain 1. Clause 6.8.1 sets the others,
// with the center and surround mix levels at -3 dB. The center goes into
// left and right at -3 dB. A surround pair goes into left and right at
// -3 dB. A single surround goes into left and right at -6 dB, or into a
// surround pair at -3 dB, and a surround pair goes into a single surround at
// -3 dB. A mono output sums the stereo downmix at -3 dB. An LFE channel goes
// to the LFE output, or is dropped when the output has none.
//
// Clause 6.8 has no 7.1 downmix. When only the source has both surround
// pairs, each side channel and the back channel on the same side are mixed
// at -3 dB into one surround channel, which then downmixes as above. When
// only the output has both pairs, the source surrounds go to the pair of the
// same kind, or to the side pair, and the other pair is silent.
//
// All gains are then attenuated equally so that no output can exceed full
// scale, as clause 6.8.1 describes. A 5.0 to stereo downmix is 7.65 dB
// quieter than its loudest input channel.
//
// When the output layout equals the source layout, ConvertLayout returns
// source unchanged. When the output holds the same channels in another
// order, the channels are reordered without a mix.
func ConvertLayout[T Sample](source Source[T], output Layout) (Source[T], error) {
	if source == nil {
		return nil, fmt.Errorf("%w: layout conversion requires a source", ErrFormat)
	}
	input := source.PCMFormat().Layout
	if slices.Equal(input, output) {
		return source, nil
	}
	gains, err := LayoutGains(input, output)
	if err != nil {
		return nil, err
	}
	return MapChannels(source, output, gains)
}

// LayoutGains returns the gain matrix that ConvertLayout applies from one
// layout to another, with one row per output channel and one column per input
// channel. It returns [ErrFormat] when ConvertLayout does not support the
// conversion.
func LayoutGains(from, to Layout) ([][]float64, error) {
	if gains, ok := reorder(from, to); ok {
		return gains, nil
	}
	return defaultDownmix.gains(from, to)
}

// CanConvertLayout reports whether ConvertLayout supports from to to.
func CanConvertLayout(from, to Layout) bool {
	_, err := LayoutGains(from, to)
	return err == nil
}

// reorder returns the gain-1 matrix when to holds the channels of from in
// another order.
func reorder(from, to Layout) ([][]float64, bool) {
	if len(from) != len(to) {
		return nil, false
	}
	gains := make([][]float64, len(to))
	for o, ch := range to {
		i := slices.Index(from, ch)
		if i < 0 {
			return nil, false
		}
		gains[o] = make([]float64, len(from))
		gains[o][i] = 1
	}
	return gains, true
}

// minus3dB is the -3 dB gain of clause 6.8, and the default center and
// surround mix level of Tables 4.4 and 4.5.
const minus3dB = 0.7071067811865476

// downmix holds the clause 6.8 parameters. The levels can later come from
// stream metadata such as the AC-3 cmixlev and surmixlev fields.
type downmix struct {
	clev, slev float64 // Center and surround mix levels.
	normalize  bool
}

var defaultDownmix = downmix{clev: minus3dB, slev: minus3dB, normalize: true}

// gains returns the MapChannels matrix from one layout to another.
func (d downmix) gains(from, to Layout) ([][]float64, error) {
	in, err := parseMixConfig(from)
	if err != nil {
		return nil, err
	}
	out, err := parseMixConfig(to)
	if err != nil {
		return nil, err
	}
	switch {
	case in.has(slotLb) && !out.has(slotLb):
		return d.foldPairs(from, to, in)
	case out.has(slotLb) && !in.has(slotLb):
		return d.spreadPairs(from, to, in, out)
	}
	gains := make([][]float64, len(to))
	for i := range gains {
		gains[i] = make([]float64, len(from))
	}
	mix := func(dst, src mixSlot, g float64) {
		if o, i := out.index[dst], in.index[src]; o >= 0 && i >= 0 {
			gains[o][i] += g
		}
	}
	mix(slotLFE, slotLFE, 1)

	if out.fronts() == 1 {
		// Sum the stereo downmix at -3 dB.
		lo := d
		lo.normalize = false
		stereo, err := lo.gains(withoutLFE(from), StereoLayout)
		if err != nil {
			return nil, err
		}
		c, col := out.index[slotC], 0
		for i, ch := range from {
			if ch == Subwoofer {
				continue
			}
			gains[c][i] = minus3dB * (stereo[0][col] + stereo[1][col])
			col++
		}
		return d.normalized(gains), nil
	}

	for _, s := range []mixSlot{slotL, slotC, slotR, slotS, slotLs, slotRs, slotLb, slotRb} {
		mix(s, s, 1)
	}
	if out.fronts() == 2 {
		switch in.fronts() {
		case 1:
			mix(slotL, slotC, minus3dB)
			mix(slotR, slotC, minus3dB)
		case 3:
			mix(slotL, slotC, d.clev)
			mix(slotR, slotC, d.clev)
		}
	}
	switch in.rears() {
	case 1:
		switch out.rears() {
		case 0:
			mix(slotL, slotS, d.slev*minus3dB)
			mix(slotR, slotS, d.slev*minus3dB)
		case 2:
			mix(slotLs, slotS, minus3dB)
			mix(slotRs, slotS, minus3dB)
		}
	case 2:
		switch out.rears() {
		case 0:
			mix(slotL, slotLs, d.slev)
			mix(slotR, slotRs, d.slev)
		case 1:
			mix(slotS, slotLs, minus3dB)
			mix(slotS, slotRs, minus3dB)
		}
	}
	return d.normalized(gains), nil
}

// foldPairs mixes the back pair of from into its side pair at -3 dB, then
// downmixes the result to a layout with at most one surround pair.
func (d downmix) foldPairs(from, to Layout, in mixConfig) ([][]float64, error) {
	inner := d
	inner.normalize = false
	back := []int{in.index[slotLb], in.index[slotRb]}
	folded := removeChannels(from, back)
	sub, err := inner.gains(folded, to)
	if err != nil {
		return nil, err
	}
	gains := make([][]float64, len(to))
	for o := range gains {
		gains[o] = make([]float64, len(from))
		col := 0
		for i := range from {
			if slices.Contains(back, i) {
				continue
			}
			gains[o][i] = sub[o][col]
			col++
		}
		for k, side := range []int{in.index[slotLs], in.index[slotRs]} {
			g := gains[o][side]
			gains[o][side] = g * minus3dB
			gains[o][back[k]] = g * minus3dB
		}
	}
	return d.normalized(gains), nil
}

// spreadPairs maps from to an output with both surround pairs. The source
// surrounds go to the back pair when they are a back pair, and to the side
// pair otherwise.
func (d downmix) spreadPairs(from, to Layout, in, out mixConfig) ([][]float64, error) {
	inner := d
	inner.normalize = false
	unused := []int{out.index[slotLb], out.index[slotRb]}
	if in.has(slotLs) && from[in.index[slotLs]] == BackLeft {
		unused = []int{out.index[slotLs], out.index[slotRs]}
	}
	sub, err := inner.gains(from, removeChannels(to, unused))
	if err != nil {
		return nil, err
	}
	gains := make([][]float64, len(to))
	row := 0
	for o := range gains {
		if slices.Contains(unused, o) {
			gains[o] = make([]float64, len(from))
			continue
		}
		gains[o] = sub[row]
		row++
	}
	return d.normalized(gains), nil
}

func removeChannels(layout Layout, indexes []int) Layout {
	out := make(Layout, 0, len(layout))
	for i, ch := range layout {
		if !slices.Contains(indexes, i) {
			out = append(out, ch)
		}
	}
	return out
}

// normalized scales all gains by the same factor so that the gains of every
// output sum to at most 1.
func (d downmix) normalized(gains [][]float64) [][]float64 {
	if !d.normalize {
		return gains
	}
	scale := 1.0
	for _, row := range gains {
		var sum float64
		for _, g := range row {
			sum += math.Abs(g)
		}
		scale = max(scale, sum)
	}
	for _, row := range gains {
		for i := range row {
			row[i] /= scale
		}
	}
	return gains
}

func withoutLFE(layout Layout) Layout {
	out := make(Layout, 0, len(layout))
	for _, ch := range layout {
		if ch != Subwoofer {
			out = append(out, ch)
		}
	}
	return out
}

// mixSlot is a channel of the AC-3 channel configurations.
type mixSlot int

const (
	slotL mixSlot = iota
	slotC
	slotR
	slotS
	slotLs
	slotRs
	slotLb // Back pair of a layout that also has a side pair.
	slotRb
	slotLFE
	slotCount
)

// mixConfig holds the plane index of each slot in a layout, or -1.
type mixConfig struct{ index [slotCount]int }

func (c mixConfig) has(s mixSlot) bool { return c.index[s] >= 0 }

func (c mixConfig) fronts() int {
	n := 0
	for _, s := range []mixSlot{slotL, slotC, slotR} {
		if c.has(s) {
			n++
		}
	}
	return n
}

func (c mixConfig) rears() int {
	switch {
	case c.has(slotS):
		return 1
	case c.has(slotLs):
		return 2
	}
	return 0
}

func parseMixConfig(layout Layout) (mixConfig, error) {
	var c mixConfig
	for i := range c.index {
		c.index[i] = -1
	}
	bad := func(format string, args ...any) (mixConfig, error) {
		return mixConfig{}, fmt.Errorf("%w: layout %v is not an AC-3 channel configuration: "+format,
			append([]any{ErrFormat, layout}, args...)...)
	}
	for i, ch := range layout {
		var s mixSlot
		switch ch {
		case FrontLeft:
			s = slotL
		case FrontRight:
			s = slotR
		case FrontCenter, Mono:
			s = slotC
		case BackCenter:
			s = slotS
		case SideLeft:
			s = slotLs
		case SideRight:
			s = slotRs
		case BackLeft:
			s = slotLb
		case BackRight:
			s = slotRb
		case Subwoofer:
			s = slotLFE
		default:
			return bad("channel %s", ch)
		}
		if c.has(s) {
			return bad("channel %s repeats a position", ch)
		}
		c.index[s] = i
	}
	if !c.has(slotLs) && !c.has(slotRs) {
		// A back pair alone is the surround pair.
		c.index[slotLs], c.index[slotRs] = c.index[slotLb], c.index[slotRb]
		c.index[slotLb], c.index[slotRb] = -1, -1
	}
	switch {
	case c.has(slotL) != c.has(slotR):
		return bad("left and right must come together")
	case c.has(slotLs) != c.has(slotRs), c.has(slotLb) != c.has(slotRb):
		return bad("left and right surround must come together")
	case c.has(slotS) && c.has(slotLs):
		return bad("a single surround excludes a surround pair")
	case c.fronts() == 0:
		return bad("no front channel")
	case c.fronts() == 1 && c.rears() > 0:
		return bad("one front channel has no surround")
	}
	return c, nil
}
