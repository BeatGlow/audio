package m4a

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio/internal/m4a/box"
)

// TrackInfo describes one audio track of the movie, in file order.
type TrackInfo struct {
	TrackID uint32
	Enabled bool   // tkhd track_enabled flag.
	Codec   string // Type of the first sample entry.
}

// Tracks lists the audio ("soun") tracks of the movie when the reader selected
// one with WithAudioTrack. It is nil otherwise.
func (rd *Reader) Tracks() []TrackInfo { return rd.tracks }

func (rd *Reader) listTracks(all []*track) {
	if !rd.sel.any {
		return
	}
	rd.tracks = make([]TrackInfo, len(all))
	for i, tr := range all {
		rd.tracks[i] = TrackInfo{TrackID: tr.trackID, Enabled: tr.enabled, Codec: tr.codec.String()}
	}
}

// cttsRun is a run of samples with one composition time offset.
type cttsRun = box.CttsRun

// appendCtts appends count samples with the given offset, merging equal runs.
func appendCtts(runs []cttsRun, count uint32, offset int64) []cttsRun {
	if count == 0 {
		return runs
	}
	if n := len(runs); n > 0 && runs[n-1].Offset == offset && count <= math.MaxUint32-runs[n-1].Count {
		runs[n-1].Count += count
		return runs
	}
	return append(runs, cttsRun{Count: count, Offset: offset})
}

// normalizeCtts merges runs and drops the table when every offset is zero.
func normalizeCtts(in []cttsRun) []cttsRun {
	var out []cttsRun
	zero := true
	for _, r := range in {
		out = appendCtts(out, r.Count, r.Offset)
		zero = zero && r.Offset == 0
	}
	if zero {
		return nil
	}
	return out
}

// timeCursor remembers where the timing runs stood for one sample, so that
// reading in order costs a step per sample and a jump costs one walk.
type timeCursor struct {
	valid  bool
	sample int
	run    int
	inRun  uint32
	acc    uint64 // Sum of the durations (or of nothing, for ctts) before sample.
}

// NextOffset returns the file offset of the access unit the next
// ReadFrameInto call reads. ok is false at the end of the track.
func (rd *Reader) NextOffset() (offset int64, ok bool) {
	if rd.nextSample >= rd.sampleCount {
		return 0, false
	}
	return rd.curOffset, true
}

// NextSample returns the index of the access unit the next ReadFrameInto call
// reads.
func (rd *Reader) NextSample() int { return rd.nextSample }

// NextTiming returns the decoding time and duration, in media ticks, and the
// composition offset of the access unit the next ReadFrameInto call reads.
// ok is false at the end of the track or when the track has no sample timing.
func (rd *Reader) NextTiming() (dts uint64, duration uint32, offset int64, ok bool) {
	if rd.nextSample >= rd.sampleCount || len(rd.timeRuns) == 0 {
		return 0, 0, 0, false
	}
	c := &rd.tc
	switch {
	case c.valid && c.sample == rd.nextSample:
	case c.valid && c.sample+1 == rd.nextSample && c.run < len(rd.timeRuns):
		c.acc += uint64(rd.timeRuns[c.run].Delta)
		c.sample++
		if c.inRun++; c.inRun >= rd.timeRuns[c.run].Count {
			c.run++
			c.inRun = 0
		}
	default:
		*c = walkTime(rd.timeRuns, rd.nextSample)
	}
	if c.run >= len(rd.timeRuns) {
		return 0, 0, 0, false
	}
	return c.acc, rd.timeRuns[c.run].Delta, rd.compositionOffset(rd.nextSample), true
}

// walkTime finds the cursor for sample by summing the runs before it.
func walkTime(runs []box.SttsRun, sample int) timeCursor {
	c := timeCursor{valid: true, sample: sample}
	left := uint64(sample)
	for i, r := range runs {
		if left < uint64(r.Count) {
			c.run, c.inRun = i, uint32(left)
			c.acc += left * uint64(r.Delta)
			return c
		}
		left -= uint64(r.Count)
		c.acc += uint64(r.Count) * uint64(r.Delta)
	}
	c.run = len(runs)
	return c
}

// compositionOffset returns the composition time offset of a sample.
func (rd *Reader) compositionOffset(sample int) int64 {
	if rd.ctts == nil {
		return 0
	}
	c := &rd.cc
	switch {
	case c.valid && c.sample == sample:
	case c.valid && c.sample+1 == sample && c.run < len(rd.ctts):
		c.sample++
		if c.inRun++; c.inRun >= rd.ctts[c.run].Count {
			c.run++
			c.inRun = 0
		}
	default:
		*c = timeCursor{valid: true, sample: sample}
		left := uint64(sample)
		for i, r := range rd.ctts {
			if left < uint64(r.Count) {
				c.run, c.inRun = i, uint32(left)
				break
			}
			left -= uint64(r.Count)
			c.run = i + 1
		}
	}
	if c.run >= len(rd.ctts) {
		return 0
	}
	return rd.ctts[c.run].Offset
}

// SeekTick moves the cursor to the last access unit whose presentation time
// (decoding time plus composition offset) is at or before tick, in media
// ticks, and returns it with that time. A tick before the first access unit
// selects the first, and a tick past the end selects the last. A track with
// no sample timing returns an error wrapping ErrUnsupported.
func (rd *Reader) SeekTick(tick uint64) (sample int, pts int64, err error) {
	if len(rd.timeRuns) == 0 || rd.sampleCount == 0 {
		return 0, 0, fmt.Errorf("go-m4a: track has no sample timing: %w", ErrUnsupported)
	}
	idx, _, ok := locateTick(rd.timeRuns, tick)
	if !ok {
		idx = int64(rd.sampleCount - 1)
	}
	if idx >= int64(rd.sampleCount) {
		idx = int64(rd.sampleCount - 1)
	}
	// Decoding order can differ from presentation order by the composition
	// offset. Step back to a unit that is not later than the target.
	for idx > 0 {
		c := walkTime(rd.timeRuns, int(idx))
		if c.run >= len(rd.timeRuns) || int64(c.acc)+rd.compositionOffset(int(idx)) <= int64(tick) {
			break
		}
		idx--
	}
	if err := rd.SeekSample(int(idx)); err != nil {
		return 0, 0, err
	}
	dts, _, offset, _ := rd.NextTiming()
	return int(idx), int64(dts) + offset, nil
}
