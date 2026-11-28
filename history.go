package audio

import (
	"math"
	"sync"

	"github.com/BeatGlow/audio/dsp"
)

// History stores bounded PCM windows for concurrent stream and render callers.
// Its zero value cannot store frames.
type History struct {
	mu           sync.RWMutex
	samples      []dsp.Stereo
	next         int
	count        int
	end          uint64
	start        uint64
	captureEpoch uint64
	epoch        uint64
	pcmCount     int
	pcmEpoch     uint64
}

// NewHistory returns a history with room for capacityFrames stereo frames.
// A nonpositive capacity creates an empty history that cannot store frames.
func NewHistory(capacityFrames int) *History {
	return &History{samples: make([]dsp.Stereo, max(0, capacityFrames))}
}

// AddBatch copies frames using their offsets within the capture epoch. Short
// gaps are filled with silence, and gaps at least as large as the capacity
// discard previous frames. Older capture epochs and duplicate frames are ignored.
func (h *History) AddBatch(batch StreamBatch) {
	if len(batch.Frames) == 0 || uint64(len(batch.Frames)) > math.MaxUint64-batch.FirstFrame {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if batch.Epoch < h.captureEpoch || len(h.samples) == 0 {
		return
	}
	h.advanceEpoch(batch.Epoch)

	first := batch.FirstFrame
	end := first + uint64(len(batch.Frames))
	if h.count == 0 {
		h.start, h.end = first, first
	}
	if end <= h.end {
		return
	}

	frames := batch.Frames
	if first < h.end {
		frames = frames[h.end-first:]
	} else if gap := first - h.end; gap != 0 {
		h.pcmCount = 0
		h.pcmEpoch++
		if gap >= uint64(len(h.samples)) {
			h.next, h.count = 0, 0
			h.start = first
			h.epoch++
		} else {
			h.appendSilence(int(gap))
		}
	}

	if len(frames) >= len(h.samples) {
		frames = frames[len(frames)-len(h.samples):]
		h.next, h.count = 0, 0
	}
	firstPart := min(len(frames), len(h.samples)-h.next)
	copyStereo(h.samples[h.next:], frames[:firstPart])
	copyStereo(h.samples, frames[firstPart:])
	h.next = (h.next + len(frames)) % len(h.samples)
	h.count = min(h.count+len(frames), len(h.samples))
	h.pcmCount = min(h.pcmCount+len(frames), len(h.samples))
	h.end = end
}

func copyStereo(dst []dsp.Stereo, frames []StereoSample) {
	for i, frame := range frames {
		dst[i] = dsp.Stereo{frame.Left, frame.Right}
	}
}

func (h *History) appendSilence(n int) {
	cleared := min(n, len(h.samples)-h.next)
	clear(h.samples[h.next : h.next+cleared])
	clear(h.samples[:n-cleared])
	h.next = (h.next + n) % len(h.samples)
	h.count = min(h.count+n, len(h.samples))
}

// CaptureEpoch returns the most recent capture epoch accepted or advanced to.
func (h *History) CaptureEpoch() uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.captureEpoch
}

// AdvanceEpoch drops history when capture advances to a newer epoch.
func (h *History) AdvanceEpoch(epoch uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.advanceEpoch(epoch)
}

func (h *History) advanceEpoch(epoch uint64) {
	if epoch <= h.captureEpoch {
		return
	}
	h.captureEpoch = epoch
	h.next, h.count, h.pcmCount = 0, 0, 0
	h.start, h.end = 0, 0
	h.epoch++
	h.pcmEpoch++
}

// Snapshot copies the latest complete window, including silence for short gaps.
func (h *History) Snapshot(dst []dsp.Stereo) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.copyEndingAt(dst, h.end)
}

// SnapshotConsecutive copies the latest complete window of real PCM. Its local
// generation changes on every gap and capture epoch advance.
func (h *History) SnapshotConsecutive(dst []dsp.Stereo) (generation uint64, ok bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.pcmEpoch, len(dst) <= h.pcmCount && h.copyEndingAt(dst, h.end)
}

// SnapshotAt copies the latest complete window on the hop grid. firstEnd and
// end are exclusive frame offsets within the capture epoch. firstEnd is the
// earliest desired boundary and gridStart is that boundary adjusted for the
// start of the available segment. generation changes on capture restarts and
// gaps that discard the previous history.
func (h *History) SnapshotAt(dst []dsp.Stereo, firstEnd, hopFrames uint64) (ok bool, end, generation, gridStart uint64) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.snapshotAt(dst, firstEnd, hopFrames)
}

// SnapshotGrowingAt uses the available PCM until the destination fills, then
// follows the same hop grid as SnapshotAt. On success, it writes frames samples.
func (h *History) SnapshotGrowingAt(dst []dsp.Stereo, firstEnd, hopFrames uint64) (ok bool, end, generation, gridStart uint64, frames int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	frames = min(h.count, len(dst))
	ok, end, generation, gridStart = h.snapshotAt(dst[:frames], firstEnd, hopFrames)
	return ok, end, generation, gridStart, frames
}

func (h *History) snapshotAt(dst []dsp.Stereo, firstEnd, hopFrames uint64) (bool, uint64, uint64, uint64) {
	if uint64(len(dst)) > math.MaxUint64-h.start {
		return false, h.end, h.epoch, math.MaxUint64
	}
	gridStart := max(firstEnd, h.start+uint64(len(dst)))
	if hopFrames == 0 || h.end < gridStart {
		return false, h.end, h.epoch, gridStart
	}
	latest := gridStart + (h.end-gridStart)/hopFrames*hopFrames
	return h.copyEndingAt(dst, latest), latest, h.epoch, gridStart
}

func (h *History) copyEndingAt(dst []dsp.Stereo, end uint64) bool {
	if len(dst) == 0 || h.count < len(dst) || end > h.end || end < uint64(len(dst)) {
		return false
	}
	if end-uint64(len(dst)) < h.end-uint64(h.count) {
		return false
	}
	size := len(h.samples)
	lag := int(h.end - end)
	first := (h.next + size - lag%size - len(dst)) % size
	if first < 0 {
		first += size
	}
	n := copy(dst, h.samples[first:])
	copy(dst[n:], h.samples[:first])
	return true
}
