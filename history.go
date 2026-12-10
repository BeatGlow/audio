package audio

import (
	"fmt"
	"math"
	"sync"
)

// History stores bounded PCM windows for concurrent stream and render callers.
// Its zero value cannot store frames.
type History[T Sample] struct {
	mu           sync.RWMutex
	format       Format
	planes       Buffer[T]
	capacity     int
	silence      T
	next         int
	count        int
	end          uint64
	start        uint64
	captureEpoch uint64
	epoch        uint64
	pcmCount     int
	pcmEpoch     uint64
}

// NewHistory returns a planar history with the specified PCM format and capacity.
// A nonpositive capacity creates an empty history that cannot store frames.
func NewHistory[T Sample](format Format, capacityFrames int) (*History[T], error) {
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	channels := len(format.Layout)
	capacity := max(0, capacityFrames)
	if capacity > math.MaxInt/channels {
		return nil, fmt.Errorf("%w: history capacity is too large", ErrFormat)
	}
	planes := make(Buffer[T], channels)
	BufferPlanes(planes, make([]T, capacity*channels), capacity, capacity)
	h := &History[T]{
		format:   format.Clone(),
		planes:   planes,
		capacity: capacity,
	}
	if format.Encoding.Kind == UnsignedPCM {
		h.silence = T(uint32(1) << (format.Encoding.Bits - 1))
	}
	return h, nil
}

// PCMFormat returns the fixed format in which History stores its planes.
func (h *History[T]) PCMFormat() Format { return h.format.Clone() }

// AddBlock copies frames in the history's plane order at firstFrame within epoch.
// Short gaps are filled with silence. Gaps at least as large as the capacity
// discard previous frames. Older capture epochs and duplicate frames are ignored.
func (h *History[T]) AddBlock(block Buffer[T], epoch, firstFrame uint64) error {
	if len(block) == 0 || h.capacity == 0 {
		return nil
	}
	frames := len(block[0])
	if !validPlanes(block, len(h.planes), frames) {
		return fmt.Errorf("%w: history block must have one equally sized plane per channel", ErrFormat)
	}
	if frames == 0 {
		return nil
	}
	if uint64(frames) > math.MaxUint64-firstFrame {
		return fmt.Errorf("%w: history frame offsets overflow", ErrFormat)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if epoch < h.captureEpoch {
		return nil
	}
	h.advanceEpoch(epoch)

	first := firstFrame
	end := first + uint64(frames)
	if h.count == 0 {
		h.start, h.end = first, first
	}
	if end <= h.end {
		return nil
	}

	skip := 0
	if first < h.end {
		skip = int(h.end - first)
	} else if gap := first - h.end; gap != 0 {
		h.pcmCount = 0
		h.pcmEpoch++
		if gap >= uint64(h.capacity) {
			h.next, h.count = 0, 0
			h.start = first
			h.epoch++
		} else {
			h.appendSilence(int(gap))
		}
	}

	if frames-skip >= h.capacity {
		skip = frames - h.capacity
		h.next, h.count = 0, 0
	}
	written := frames - skip
	firstPart := min(written, h.capacity-h.next)
	for ch, plane := range h.planes {
		src := block[ch][skip:]
		copy(plane[h.next:], src[:firstPart])
		copy(plane, src[firstPart:])
	}
	h.next = (h.next + written) % h.capacity
	h.count = min(h.count+written, h.capacity)
	h.pcmCount = min(h.pcmCount+written, h.capacity)
	h.end = end
	return nil
}

func (h *History[T]) appendSilence(n int) {
	cleared := min(n, h.capacity-h.next)
	for _, plane := range h.planes {
		h.fillSilence(plane[h.next : h.next+cleared])
		h.fillSilence(plane[:n-cleared])
	}
	h.next = (h.next + n) % h.capacity
	h.count = min(h.count+n, h.capacity)
}

func (h *History[T]) fillSilence(dst []T) {
	if h.silence == 0 {
		clear(dst)
		return
	}
	for i := range dst {
		dst[i] = h.silence
	}
}

// CaptureEpoch returns the most recent capture epoch accepted or advanced to.
func (h *History[T]) CaptureEpoch() uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.captureEpoch
}

// AdvanceEpoch drops history when capture advances to a newer epoch.
func (h *History[T]) AdvanceEpoch(epoch uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.advanceEpoch(epoch)
}

func (h *History[T]) advanceEpoch(epoch uint64) {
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
// The destination must have one equally sized plane per history channel.
func (h *History[T]) Snapshot(dst Buffer[T]) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.copyEndingAt(dst, h.windowFrames(dst), h.end)
}

// SnapshotConsecutive copies the latest complete window of real PCM. Its local
// generation changes on every gap and capture epoch advance.
func (h *History[T]) SnapshotConsecutive(dst Buffer[T]) (generation uint64, ok bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	frames := h.windowFrames(dst)
	return h.pcmEpoch, frames <= h.pcmCount && h.copyEndingAt(dst, frames, h.end)
}

// SnapshotAt copies the latest complete window on the hop grid. firstEnd and
// end are exclusive frame offsets within the capture epoch. firstEnd is the
// earliest desired boundary and gridStart is that boundary adjusted for the
// start of the available segment. generation changes on capture restarts and
// gaps that discard the previous history.
func (h *History[T]) SnapshotAt(dst Buffer[T], firstEnd, hopFrames uint64) (ok bool, end, generation, gridStart uint64) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.snapshotAt(dst, h.windowFrames(dst), firstEnd, hopFrames)
}

// SnapshotGrowingAt uses the available PCM until the destination fills, then
// follows the same hop grid as SnapshotAt. On success, it writes frames samples
// per channel.
func (h *History[T]) SnapshotGrowingAt(dst Buffer[T], firstEnd, hopFrames uint64) (ok bool, end, generation, gridStart uint64, frames int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	frames = min(h.count, h.windowFrames(dst))
	ok, end, generation, gridStart = h.snapshotAt(dst, frames, firstEnd, hopFrames)
	return ok, end, generation, gridStart, frames
}

func (h *History[T]) windowFrames(dst Buffer[T]) int {
	if len(dst) == 0 || !validPlanes(dst, len(h.planes), len(dst[0])) {
		return 0
	}
	return len(dst[0])
}

func (h *History[T]) snapshotAt(dst Buffer[T], frames int, firstEnd, hopFrames uint64) (bool, uint64, uint64, uint64) {
	if uint64(frames) > math.MaxUint64-h.start {
		return false, h.end, h.epoch, math.MaxUint64
	}
	gridStart := max(firstEnd, h.start+uint64(frames))
	if hopFrames == 0 || h.end < gridStart {
		return false, h.end, h.epoch, gridStart
	}
	latest := gridStart + (h.end-gridStart)/hopFrames*hopFrames
	return h.copyEndingAt(dst, frames, latest), latest, h.epoch, gridStart
}

func (h *History[T]) copyEndingAt(dst Buffer[T], frames int, end uint64) bool {
	if frames == 0 || h.count < frames || end > h.end || end < uint64(frames) {
		return false
	}
	if end-uint64(frames) < h.end-uint64(h.count) {
		return false
	}
	size := h.capacity
	lag := int(h.end - end)
	first := (h.next + size - lag%size - frames) % size
	if first < 0 {
		first += size
	}
	for ch, plane := range h.planes {
		target := dst[ch][:frames]
		n := copy(target, plane[first:])
		copy(target[n:], plane[:first])
	}
	return true
}

// validPlanes reports whether planes has one plane per channel, each frames
// long.
func validPlanes[T Sample](planes [][]T, channels, frames int) bool {
	if len(planes) != channels {
		return false
	}
	for _, plane := range planes {
		if len(plane) != frames {
			return false
		}
	}
	return true
}
