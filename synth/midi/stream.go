package midi

import (
	"io"
	"time"
)

// Arrival is an [Input] stamped with the time its last byte arrived.
type Arrival struct {
	// Time is when the read that delivered the final byte of the item
	// returned. Items completed by the same read share one time.
	Time time.Time
	Input
}

// ArrivalReader turns an [io.Reader] of raw MIDI 1.0 bytes, such as a MIDI
// input port, into a sequence of [Arrival] values. It applies a [Parser], so
// running status, interleaved realtime bytes and system exclusive messages
// follow the parser rules.
//
// The arrival time is the wall-clock time at which the underlying read
// returned, so it includes any delay the source added before the read. An
// ArrivalReader is not safe for concurrent use.
type ArrivalReader struct {
	// MaxSysEx limits the size of a system exclusive message, as
	// [Parser.MaxSysEx] does. Set it before the first call to Next.
	MaxSysEx int

	// Now returns the arrival time. A nil Now selects [time.Now]. Set it
	// before the first call to Next, for example to inject a clock in tests.
	Now func() time.Time

	r       io.Reader
	parser  Parser
	started bool
	buf     [512]byte
	queue   []Arrival
	err     error
}

// NewArrivalReader returns an ArrivalReader of the MIDI bytes in r.
func NewArrivalReader(r io.Reader) *ArrivalReader { return &ArrivalReader{r: r} }

// Next blocks until the next item is complete and returns it. It returns the
// error of the underlying reader, such as [io.EOF], once every item parsed
// before that error was returned. Items that complete in the same read come
// back in stream order.
func (r *ArrivalReader) Next() (Arrival, error) {
	if !r.started {
		r.started = true
		r.parser.MaxSysEx = r.MaxSysEx
	}
	for len(r.queue) == 0 {
		if r.err != nil {
			return Arrival{}, r.err
		}
		n, err := r.r.Read(r.buf[:])
		now := time.Now
		if r.Now != nil {
			now = r.Now
		}
		if n > 0 {
			at := now()
			r.parser.Parse(r.buf[:n], func(in Input) bool {
				r.queue = append(r.queue, Arrival{Time: at, Input: in})
				return true
			})
		}
		if err != nil {
			r.err = err
		}
	}
	e := r.queue[0]
	r.queue[0] = Arrival{}
	r.queue = r.queue[1:]
	if len(r.queue) == 0 {
		r.queue = nil
	}
	return e, nil
}
