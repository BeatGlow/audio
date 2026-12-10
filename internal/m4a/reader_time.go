package m4a

import (
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/m4a/box"
)

// appendTimeRun appends count samples of the given duration to runs, dropping an
// empty run, merging into the previous run when the duration is equal and
// starting a new one instead of letting its Count pass MaxUint32.
func appendTimeRun(runs []box.SttsRun, count, delta uint32) []box.SttsRun {
	if count == 0 {
		return runs
	}
	if n := len(runs); n > 0 && runs[n-1].Delta == delta {
		room := math.MaxUint32 - runs[n-1].Count
		if count <= room {
			runs[n-1].Count += count
			return runs
		}
		runs[n-1].Count = math.MaxUint32
		count -= room
	}
	return append(runs, box.SttsRun{
		Count: count,
		Delta: delta,
	})
}

// sumTicks returns the total duration of runs in media ticks, saturating at
// MaxUint64. Each Count*Delta is a product of two uint32 values, so it fits.
func sumTicks(runs []box.SttsRun) uint64 {
	var sum uint64
	for _, r := range runs {
		var carry uint64
		sum, carry = bits.Add64(sum, uint64(r.Count)*uint64(r.Delta), 0)
		if carry != 0 {
			return math.MaxUint64
		}
	}
	return sum
}

// rescaleTicks converts v from a timescale of from ticks per second to one of to,
// rounding to nearest with halves up. ok is false when from is zero or the result
// does not fit uint64.
func rescaleTicks(v uint64, from, to uint32) (uint64, bool) {
	return audio.Rescale(v, uint64(to), uint64(from), audio.RoundNearest)
}

// locateTick finds the sample whose duration span holds target, returning its
// index and the tick offset into it. A run with a zero Delta contributes samples
// but no time, so its samples are never returned. ok is false when target is at
// or past the total. Count and Delta are widened before every product, since a
// uint32 product would truncate silently.
func locateTick(runs []box.SttsRun, target uint64) (sample int64, off uint64, ok bool) {
	var acc, idx uint64
	for _, r := range runs {
		if r.Delta == 0 {
			idx += uint64(r.Count)
			continue
		}
		rem := target - acc // acc <= target: only runs wholly below target are added
		k := rem / uint64(r.Delta)
		if k < uint64(r.Count) {
			return int64(idx + k), rem - k*uint64(r.Delta), true
		}
		acc += uint64(r.Count) * uint64(r.Delta)
		idx += uint64(r.Count)
	}
	return 0, 0, false
}
