package synth

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
)

type voiceTimeline struct {
	frame  int64
	events []VoiceEvent
	next   int
}

func (t *voiceTimeline) validateFrame(frame int64) error {
	if frame < t.frame || frame == math.MaxInt64 {
		return fmt.Errorf("voice control frame %d is outside the remaining timeline", frame)
	}
	return nil
}

func (t *voiceTimeline) validateRead(frames int) error {
	if int64(frames) > math.MaxInt64-t.frame {
		return errors.New("voice frame position overflow")
	}
	return nil
}

func (t *voiceTimeline) enqueue(event VoiceEvent) {
	if t.next > 0 && len(t.events) == cap(t.events) {
		remaining := copy(t.events, t.events[t.next:])
		clear(t.events[remaining:])
		t.events = t.events[:remaining]
		t.next = 0
	}
	i := t.next + sort.Search(len(t.events)-t.next, func(i int) bool {
		return t.events[t.next+i].Frame > event.Frame
	})
	t.events = slices.Insert(t.events, i, event)
}

func (t *voiceTimeline) applyControls(apply func(Control)) {
	for t.next < len(t.events) && t.events[t.next].Frame == t.frame {
		apply(t.events[t.next].Control)
		t.events[t.next] = VoiceEvent{}
		t.next++
	}
	if t.next == len(t.events) {
		t.events = t.events[:0]
		t.next = 0
	}
}

func (t *voiceTimeline) blockSize(limit int) int {
	if t.next < len(t.events) {
		return int(min(int64(limit), t.events[t.next].Frame-t.frame))
	}
	return limit
}
