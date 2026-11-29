package dts

import (
	_ "embed"
	"encoding/binary"
)

const (
	fixedLFEBits      = 23
	fixedLFEQuantizer = 4697620 // Q23 representation of 16 × 0.035.
	fixedLFEPhases    = 64
	fixedLFETaps      = 8
)

// The table is a signed Q23 impulse response. See CORE.md for provenance.
//
//go:embed tables/lfe-fixed-q23.bin
var fixedCoreLFEBytes []byte

var fixedCoreLFEPhases = func() [fixedLFEPhases][fixedLFETaps]int32 {
	var phases [fixedLFEPhases][fixedLFETaps]int32
	for phase := range phases {
		for tap := range phases[phase] {
			offset := (phase + tap*fixedLFEPhases) * 4
			phases[phase][tap] = int32(binary.LittleEndian.Uint32(fixedCoreLFEBytes[offset:]))
		}
	}
	return phases
}()

type fixedCoreLFE struct {
	history [2 * fixedLFETaps]int32
	current int
}

func (lfe *fixedCoreLFE) synthesizeValue(value int32, dst []int32) {
	lfe.current = (lfe.current - 1) & (fixedLFETaps - 1)
	lfe.history[lfe.current] = value
	lfe.history[lfe.current+fixedLFETaps] = value
	history := lfe.history[lfe.current : lfe.current+fixedLFETaps]
	for phase := range fixedLFEPhases {
		var sum int64
		for tap, v := range history {
			sum += int64(v) * int64(fixedCoreLFEPhases[phase][tap])
		}
		dst[phase] = clipCoreSample(roundCoreQ23(sum))
	}
}

func roundCoreQ23(n int64) int64 { return (n + (1 << (fixedLFEBits - 1))) >> fixedLFEBits }

func clipCoreSample(n int64) int32 { return int32(max(-(1 << 23), min((1<<23)-1, n))) }
