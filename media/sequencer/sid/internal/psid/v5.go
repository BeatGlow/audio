package psid

import (
	"bytes"
	"fmt"
	"time"
)

// PanLayout is the SID panning layout of a version 5 header (flags bits 6-7).
type PanLayout uint8

// PanLayout values.
const (
	// PanStandard alternates left and right, starting left.
	PanStandard PanLayout = iota
	// PanLCR cycles left, center and right.
	PanLCR
	// PanCenterFirst puts the first chips in the center and alternates the rest.
	PanCenterFirst
	// PanCentered puts every chip in the center.
	PanCentered
)

// PanMode is the SID panning mode of a version 5 header (flags bits 8-9). It
// decides how the layout is applied to the chips.
type PanMode uint8

// PanMode values.
const (
	// PanDirect uses the layout unchanged.
	PanDirect PanMode = iota
	// PanReverse mirrors the layout from left to right.
	PanReverse
	// PanGroup groups consecutive chips on one position.
	PanGroup
	// PanSpread spreads the chips over contiguous blocks of positions.
	PanSpread
)

// Pan is a stereo position: left, center or right.
type Pan int8

// Pan values.
const (
	PanLeft   Pan = -1
	PanCenter Pan = 0
	PanRight  Pan = 1
)

// Version 5 multi-SID layout limits.
const (
	maxSIDs     = 15
	sidBase     = 0xd400
	sidSlotLast = 0xd7e0 // Last SID slot in the $D400 block.
	ioSlotFirst = 0xde00 // First SID slot in the $DE00 block.
	ioSlotLast  = 0xdfe0
	fmOPLBase   = 0xdf00
	metaLen     = 96 // Name, author and released area of a version 5 header.
	songLenSize = 4
)

// sidConfigs holds, per address configuration, the repeating step sizes
// (version 5, offset +7A bits 4-7).
var sidConfigs = [7]struct{ steps []int }{
	{[]int{0x20}},
	{[]int{0x40}},
	{[]int{0x80}},
	{[]int{0x100}},
	{[]int{0x20, 0x60}},
	{[]int{0x20, 0xe0}},
	{[]int{0x100, 0x300}},
}

// multiSIDAddrs generates the addresses of the SIDs after the first from the
// version 5 multi-SID byte and the start address byte. A zero config byte
// means one SID.
func multiSIDAddrs(config, start byte) ([]uint16, error) {
	if config == 0 {
		return nil, nil
	}
	count := int(config & 15)
	kind := int(config >> 4)
	if count < 2 {
		return nil, fmt.Errorf("%w: multi-SID byte $%02X holds %d SIDs", ErrInvalidHeader, config, count)
	}
	if kind >= len(sidConfigs) {
		return nil, fmt.Errorf("%w: reserved SID address configuration %d", ErrInvalidHeader, kind)
	}
	cfg := sidConfigs[kind]
	// SID #1 sits at $D400. The default SID #2 is the first step from it; a
	// valid start byte places SID #2 and the first step then leads to SID #3.
	addr, step := int(sidBase), 0
	if a := sidAddress(start); start != 0 && a != 0 {
		addr = int(a)
	} else {
		addr += cfg.steps[0]
		step = 1
	}
	var addrs []uint16
	for len(addrs) < count-1 {
		addrs = append(addrs, uint16(addr))
		addr += cfg.steps[step%len(cfg.steps)]
		step++
		if addr > sidSlotLast && addr < ioSlotFirst {
			addr += ioSlotFirst - (sidSlotLast + 0x20)
		}
		if addr > ioSlotLast {
			break
		}
	}
	if len(addrs) < count-1 {
		return nil, fmt.Errorf("%w: %d SIDs do not fit the address configuration (%d valid addresses)",
			ErrInvalidHeader, count, len(addrs)+1)
	}
	return addrs, nil
}

// headerStringsV5 reads the name, author and released strings from the shared
// 96-byte area of a version 5 header. It reports false when the area does not
// hold three non-empty strings; the caller then reads the fixed-width fields.
func headerStringsV5(data []byte) (name, author, released string, ok bool) {
	area := data[offName : offName+metaLen]
	var fields [3][]byte
	pos := 0
	for i := range fields {
		for pos < len(area) && area[pos] == 0 && i > 0 {
			pos++ // Padding after the previous terminator.
		}
		if pos >= len(area) {
			return "", "", "", false
		}
		end := bytes.IndexByte(area[pos:], 0)
		switch {
		case end < 0 && i < 2:
			return "", "", "", false
		case end < 0:
			end = len(area) - pos // Released may fill the area.
		}
		if end == 0 {
			return "", "", "", false
		}
		fields[i] = area[pos : pos+end]
		pos += end + 1
	}
	return decodeText(fields[0]), decodeText(fields[1]), decodeText(fields[2]), true
}

// splitSongLengths moves the song length table of a version 5 file out of Body.
func (f *File) splitSongLengths() error {
	if !f.embedded {
		return nil
	}
	n := f.Songs * songLenSize
	if len(f.Body) <= n {
		return fmt.Errorf("%w: %d data bytes, song length table needs %d and some code", ErrTruncated, len(f.Body), n)
	}
	table := f.Body[len(f.Body)-n:]
	lengths := make([]time.Duration, f.Songs)
	for i := range lengths {
		e := table[i*songLenSize:]
		d, err := bcdLength(be16(e), be16(e[2:]))
		if err != nil {
			return fmt.Errorf("%w: song %d length: %v", ErrInvalidHeader, i+1, err)
		}
		lengths[i] = d
	}
	f.SongLengths = lengths
	f.Body = f.Body[:len(f.Body)-n]
	return nil
}

// bcdLength decodes a song length entry: minutes and seconds in one BCD word,
// milliseconds in the other.
func bcdLength(minSec, ms uint16) (time.Duration, error) {
	digits := [7]int{}
	for i := range 4 {
		digits[i] = int(minSec >> (12 - 4*i) & 15)
	}
	for i := range 3 {
		digits[4+i] = int(ms >> (8 - 4*i) & 15)
	}
	for _, d := range digits {
		if d > 9 {
			return 0, fmt.Errorf("non-BCD digit in $%04X $%04X", minSec, ms)
		}
	}
	if ms>>12 != 0 {
		return 0, fmt.Errorf("milliseconds word $%04X has a nonzero top digit", ms)
	}
	min := digits[0]*10 + digits[1]
	sec := digits[2]*10 + digits[3]
	msec := digits[4]*100 + digits[5]*10 + digits[6]
	if sec > 59 {
		return 0, fmt.Errorf("%d seconds", sec)
	}
	return time.Duration(min)*time.Minute + time.Duration(sec)*time.Second + time.Duration(msec)*time.Millisecond, nil
}

// Pan returns the stereo position of each of n chips as the version 5 header
// asks for. ok is false for headers before version 5, which carry no hint.
func (f *File) Pan(n int) (pans []Pan, ok bool) {
	if f.Version < 5 {
		return nil, false
	}
	return PanPositions(f.PanLayout, f.PanMode, n), true
}

// PanPositions returns the positions of n chips for a layout and mode as the
// SID file format document tabulates them. n of 1 or less gives one center
// chip.
func PanPositions(layout PanLayout, mode PanMode, n int) []Pan {
	if n <= 1 {
		return make([]Pan, max(n, 0))
	}
	if layout == PanCentered {
		return make([]Pan, n)
	}
	var out []Pan
	rep := func(p Pan, count int) {
		for range count {
			out = append(out, p)
		}
	}
	third := n / 3
	switch mode {
	case PanDirect, PanReverse:
		switch layout {
		case PanStandard:
			for i := range n {
				out = append(out, Pan(i%2*2-1)) // L, R, L, R.
			}
		case PanLCR:
			for i := range n {
				out = append(out, Pan(i%3-1))
			}
		case PanCenterFirst:
			c := n - third*2
			rep(PanCenter, c)
			for i := range n - c {
				out = append(out, Pan(i%2*2-1))
			}
		}
		if mode == PanReverse {
			out = reverseSides(out, layout == PanCenterFirst)
		}
	case PanGroup:
		switch layout {
		case PanStandard:
			if n == 2 {
				return []Pan{PanLeft, PanRight}
			}
			for i := range n {
				out = append(out, Pan(i/2%2*2-1))
			}
		case PanLCR:
			groups := []int{n}
			if n > 9 {
				groups = []int{6, n - 6}
			}
			for _, g := range groups {
				side := (g + 1) / 3
				rep(PanLeft, side)
				rep(PanCenter, g-2*side)
				rep(PanRight, side)
			}
		case PanCenterFirst:
			rep(PanCenter, n-2*third)
			switch {
			case third == 1:
				out = append(out, PanLeft, PanRight)
			case third%2 == 0:
				for i := range third {
					rep(sideOf(i), 2)
				}
			case third > 1:
				rep(PanLeft, 3)
				rep(PanRight, 3)
				for i := range third - 3 {
					rep(sideOf(i), 2)
				}
			}
		}
	case PanSpread:
		switch layout {
		case PanStandard:
			left := (n + 1) / 2
			rep(PanLeft, left)
			rep(PanRight, n-left)
		case PanLCR:
			rep(PanLeft, third)
			rep(PanCenter, n-2*third)
			rep(PanRight, third)
		case PanCenterFirst:
			rep(PanCenter, n-2*third)
			rep(PanLeft, third)
			rep(PanRight, third)
		}
	}
	return out
}

// sideOf returns left for an even pair index and right for an odd one.
func sideOf(i int) Pan {
	if i%2 == 0 {
		return PanLeft
	}
	return PanRight
}

// reverseSides swaps left and right. With centerLast, the centered chips then
// move to the end, keeping their order.
func reverseSides(p []Pan, centerLast bool) []Pan {
	out := make([]Pan, 0, len(p))
	var centers int
	for _, v := range p {
		switch {
		case v == PanCenter && centerLast:
			centers++
		default:
			out = append(out, -v)
		}
	}
	return append(out, make([]Pan, centers)...)
}
