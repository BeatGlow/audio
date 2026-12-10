package midi

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
)

const defaultTempo = 500000 // Microseconds per quarter note.

// Schedule merges the tracks of a file and converts each channel voice
// message, complete system exclusive message and the messages of F7 escapes
// to an output frame at rateHz using the tempo map. It also returns the
// frame of the last event. The package documentation lists the scheduling
// rules. Invalid divisions return an error wrapping [ErrFormat], and a rate
// that is not positive one wrapping [ErrSampleRate].
func (f *File) Schedule(rateHz int) ([]FrameMessage, int64, error) {
	if rateHz <= 0 {
		return nil, 0, fmt.Errorf("%w: %d Hz is not positive", ErrSampleRate, rateHz)
	}
	if f.Format > 2 {
		return nil, 0, fmt.Errorf("%w: unknown format %d", ErrFormat, f.Format)
	}
	s, err := newScheduler(f, uint64(rateHz))
	if err != nil {
		return nil, 0, err
	}
	nev := 0
	for i := range f.Tracks {
		nev += len(f.Tracks[i].Events)
	}
	s.out = make([]FrameMessage, 0, nev)

	var last int64
	if f.Format == 2 {
		// Sequences one after another (C, maintainers' choice (#192)).
		for ti := range f.Tracks {
			if last, err = s.play([]int{ti}, last); err != nil {
				return nil, 0, err
			}
		}
		return s.out, last, nil
	}
	all := make([]int, len(f.Tracks))
	for i := range all {
		all[i] = i
	}
	if last, err = s.play(all, 0); err != nil {
		return nil, 0, err
	}
	return s.out, last, nil
}

// scheduler converts the events of a file to frames.
type scheduler struct {
	f    *File
	rate uint64
	// Constant conversion factor for SMPTE: frame = ticks*smpteNum/smpteDen.
	// smpteDen is zero for a division in ticks per quarter note.
	smpteNum, smpteDen uint64
	tpqDen             uint64 // Ticks per quarter times 10^6.
	out                []FrameMessage
}

// newScheduler checks the division of f and sets up the tick conversion.
func newScheduler(f *File, rate uint64) (*scheduler, error) {
	s := &scheduler{f: f, rate: rate}
	if f.Division.IsSMPTE() {
		tpf := uint64(f.Division.TicksPerFrame)
		if tpf == 0 {
			return nil, fmt.Errorf("%w: SMPTE division has zero ticks per frame", ErrFormat)
		}
		switch f.Division.SMPTEFormat {
		case -24, -25, -30:
			s.smpteNum, s.smpteDen = rate, uint64(-int64(f.Division.SMPTEFormat))*tpf
		case -29:
			s.smpteNum, s.smpteDen = rate*1001, 30000*tpf
		default:
			return nil, fmt.Errorf("%w: SMPTE frame rate %d", ErrFormat, f.Division.SMPTEFormat)
		}
	} else if f.Division.TicksPerQuarter == 0 { // U: SMF 1.0 gives no rule.
		return nil, fmt.Errorf("%w: zero ticks per quarter note", ErrFormat)
	}
	s.tpqDen = uint64(f.Division.TicksPerQuarter) * 1000000
	return s, nil
}

// ref points at one event of the file.
type ref struct {
	tick       int64
	key        uint64 // group<<62 | track<<32 | idx; see orderTick.
	track, idx int32
}

// byKey orders refs by tick, then by key.
func byKey(a, b ref) int {
	if a.tick != b.tick {
		if a.tick < b.tick {
			return -1
		}
		return 1
	}
	if a.key != b.key {
		if a.key < b.key {
			return -1
		}
		return 1
	}
	return 0
}

// collected holds the events of the tracks played as one tempo domain.
type collected struct {
	refs []ref
	// joined holds the system exclusive messages joined from packets, by
	// track<<32 | index of the packet that completes them, and escaped the
	// messages that F7 escapes transmit, by the same key.
	joined  map[uint64][]byte
	escaped map[uint64][]Input
}

// play schedules the given tracks as one tempo domain, with frames offset
// by base, and returns the frame of their last event.
func (s *scheduler) play(tracks []int, base int64) (int64, error) {
	c := s.collect(tracks)
	slices.SortFunc(c.refs, byKey)
	for i := 0; i < len(c.refs); {
		j := i + 1
		for j < len(c.refs) && c.refs[j].tick == c.refs[i].tick {
			j++
		}
		if j-i > 1 {
			s.orderTick(c.refs[i:j])
		}
		i = j
	}
	return s.emit(c, base)
}

// collect lists the events of tracks, joins split system exclusive messages
// and parses the bytes of F7 escapes.
func (s *scheduler) collect(tracks []int) collected {
	total := 0
	for _, ti := range tracks {
		total += len(s.f.Tracks[ti].Events)
	}
	c := collected{refs: make([]ref, 0, total)}
	for _, ti := range tracks {
		var pending []byte // a split system exclusive message so far.
		for i, e := range s.f.Tracks[ti].Events {
			switch {
			case len(e.SysEx) > 0 && Status(e.SysEx[0]) == SysExStart:
				// An F0 event, or an escape that sends 0xF0: a new
				// message, which ends any unfinished one.
				pending = nil
				if Status(e.SysEx[len(e.SysEx)-1]) != EndOfExclusive {
					pending = slices.Clone(e.SysEx)
				}
			case e.SysEx != nil && pending != nil:
				if j := slices.Index(e.SysEx, byte(EndOfExclusive)); j >= 0 {
					if c.joined == nil {
						c.joined = make(map[uint64][]byte)
					}
					c.joined[uint64(ti)<<32|uint64(i)] = append(pending, e.SysEx[:j+1]...)
					pending = nil
				} else {
					pending = append(pending, e.SysEx...)
				}
			case e.SysEx != nil:
				var p Parser
				var ins []Input
				p.Parse(e.SysEx, func(in Input) bool {
					if in.Err == nil {
						ins = append(ins, in)
					}
					return true
				})
				if c.escaped == nil {
					c.escaped = make(map[uint64][]Input)
				}
				c.escaped[uint64(ti)<<32|uint64(i)] = ins
			case e.Meta == nil:
				pending = nil
			}
			c.refs = append(c.refs, ref{e.Tick, uint64(ti)<<32 | uint64(i), int32(ti), int32(i)})
		}
	}
	return c
}

func (s *scheduler) event(r ref) *Event { return &s.f.Tracks[r.track].Events[r.idx] }

func isNoteOn(e *Event) bool {
	return e.Meta == nil && e.SysEx == nil && e.Message.Kind() == NoteOn && e.Message.Data2 != 0
}

func isNoteOff(e *Event) bool {
	k := e.Message.Kind()
	return e.Meta == nil && e.SysEx == nil && (k == NoteOff || k == NoteOn && e.Message.Data2 == 0)
}

// orderTick moves the note offs of one tick, g, ahead of its first note on.
// Group 0 holds the events before that note on, group 1 the note offs that
// end earlier notes and the events of their tracks before them and before
// the track's own first note on, group 2 the rest.
func (s *scheduler) orderTick(g []ref) {
	p := slices.IndexFunc(g, func(r ref) bool { return isNoteOn(s.event(r)) })
	if p < 0 {
		return
	}
	var started []uint16 // channel<<7 | key of note ons in this track at this tick.
	for i := 0; i < len(g); {
		j := i
		for j < len(g) && g[j].track == g[i].track {
			j++
		}
		// Within the track: the last note off of an earlier note, and the
		// index of the first note on.
		started = started[:0]
		last, first := -1, -1
		for k := i; k < j; k++ {
			ev := s.event(g[k])
			id := uint16(ev.Message.Channel())<<7 | uint16(ev.Message.Data1)
			switch {
			case isNoteOn(ev):
				started = append(started, id)
				if first < 0 {
					first = k
				}
			case isNoteOff(ev) && !slices.Contains(started, id):
				if k > p {
					last = k
				}
			}
		}
		started = started[:0]
		for k := i; k < j; k++ {
			ev := s.event(g[k])
			id := uint16(ev.Message.Channel())<<7 | uint16(ev.Message.Data1)
			group := uint64(2)
			switch {
			case k < p:
				group = 0
			case isNoteOn(ev):
				started = append(started, id)
			case isNoteOff(ev) && !slices.Contains(started, id):
				group = 1
			case k < last && (first < 0 || k < first):
				group = 1
			}
			g[k].key |= group << 62
		}
		i = j
	}
	slices.SortFunc(g, byKey)
}

// emit converts the ordered events of c to frames through the tempo map,
// appends the messages to s.out and returns the frame of the last event.
func (s *scheduler) emit(c collected, base int64) (int64, error) {
	var (
		hi, lo   uint64 // Microsecond ticks per quarter: sum of ticks*tempo.
		lastTick int64
		tempo    = uint64(defaultTempo)
	)
	var (
		cached     bool // cacheFrame is the frame of cacheTick at the current tempo.
		cacheTick  int64
		cacheFrame int64
	)
	frameAt := func(tick int64) (int64, error) {
		var fr int64
		var err error
		if cached && tick == cacheTick {
			return cacheFrame, nil
		}
		if s.smpteDen != 0 {
			fr, err = rescale(0, uint64(tick), s.smpteNum, s.smpteDen)
		} else {
			fr, err = rescale(hi, lo, s.rate, s.tpqDen)
		}
		if err == nil && fr > math.MaxInt64-base {
			err = fmt.Errorf("%w: event time overflows the frame counter", ErrFormat)
		}
		if err == nil {
			cached, cacheTick, cacheFrame = true, tick, fr+base
		}
		return fr + base, err
	}
	for _, r := range c.refs {
		e := s.event(r)
		if e.Tick > lastTick {
			ph, pl := bits.Mul64(uint64(e.Tick-lastTick), tempo)
			var carry uint64
			lo, carry = bits.Add64(lo, pl, 0)
			hi += ph + carry
			lastTick = e.Tick
		}
		if m := e.Meta; m != nil && m.Type == MetaTempo && len(m.Data) == 3 {
			tempo = uint64(m.Data[0])<<16 | uint64(m.Data[1])<<8 | uint64(m.Data[2])
		}
		id := uint64(r.track)<<32 | uint64(r.idx)
		if ins, ok := c.escaped[id]; ok {
			if len(ins) == 0 {
				continue
			}
			fr, err := frameAt(e.Tick)
			if err != nil {
				return 0, err
			}
			for _, in := range ins {
				s.out = append(s.out, FrameMessage{Frame: fr, Track: int(r.track), Message: in.Message, SysEx: in.SysEx})
			}
			continue
		}
		sysex := e.SysEx
		if whole, ok := c.joined[id]; ok {
			sysex = whole
		}
		if e.Meta != nil || sysex != nil && !ValidSysEx(sysex) {
			continue
		}
		fr, err := frameAt(e.Tick)
		if err != nil {
			return 0, err
		}
		tm := FrameMessage{Frame: fr, Track: int(r.track), Message: e.Message}
		if sysex != nil {
			tm.SysEx = slices.Clone(sysex)
		}
		s.out = append(s.out, tm)
	}
	if len(c.refs) == 0 {
		return base, nil
	}
	return frameAt(lastTick)
}

// rescale returns floor((hi:lo)*num/den), the numerator being 128 bits wide.
func rescale(hi, lo, num, den uint64) (int64, error) {
	p0h, p0l := bits.Mul64(lo, num)
	p1h, p1l := bits.Mul64(hi, num)
	w1, c := bits.Add64(p0h, p1l, 0)
	w2 := p1h + c
	q2, r := bits.Div64(0, w2, den)
	q1, r := bits.Div64(r, w1, den)
	q0, _ := bits.Div64(r, p0l, den)
	if q2 != 0 || q1 != 0 || q0 > math.MaxInt64 {
		return 0, fmt.Errorf("%w: event time overflows the frame counter", ErrFormat)
	}
	return int64(q0), nil
}
