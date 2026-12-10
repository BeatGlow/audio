package sid

import (
	"context"
	"fmt"
	"io"
	"math"
	"sync/atomic"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/scan"
)

// warmSeconds is how many seconds of output a seek renders and drops before
// its target. The analog stage settles to its DC level with a time constant
// of about 70 ms, so one second leaves an error far below one LSB.
const warmSeconds = 1

// source renders a tune. It implements audio.FrameSeeker and
// audio.FrameCounter.
type source struct {
	ctx    context.Context
	mod    *Module
	p      *player
	format audio.Format
	rate   int
	pos    int64 // Frames delivered.

	// frames is the length in frames, or -1 while unknown. setLength
	// stores it; the background length scan of the package calls that when
	// it finds where the tune ends, and the source ends there.
	frames atomic.Int64

	// scanDone is closed when the background length scan has ended. It is nil
	// when the length came from a database, the song length table or
	// [WithDuration].
	scanDone chan struct{}
}

// LengthWaiter is implemented by the source of a tune with no entry in the
// length database. The source starts a background scan of the tune for the
// point where it falls silent or starts to repeat, and ends the stream there.
type LengthWaiter interface {
	// WaitLength blocks until the scan has ended or ctx is done and reports
	// the length of the stream and whether it is known. A tune that neither
	// falls silent nor repeats within the scan limit has no known length.
	WaitLength(ctx context.Context) (time.Duration, bool)
}

func newSource(ctx context.Context, mod *Module, rate int) (*source, error) {
	if rate == 0 {
		rate = sequencer.DefaultRateHz
	}
	p, err := newPlayer(mod, rate, nil)
	if err != nil {
		return nil, err
	}
	s := &source{
		ctx:  ctx,
		mod:  mod,
		p:    p,
		rate: rate,
		format: audio.Format{
			RateHz:   rate,
			Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		},
	}
	s.frames.Store(-1)
	switch {
	case mod.length > 0:
		s.setLength(int64(math.Round(mod.length.Seconds() * float64(rate))))
	case !mod.file.FMOPL:
		// The scan watches the SID writes only, so it would take a tune
		// that plays on the FM chip for silent. Such a tune plays on
		// without end.
		s.startScan()
	}
	return s, nil
}

// startScan scans a fresh copy of the tune in the background, on its own
// machine, and ends the stream where the scan finds the tune ends: at the
// start of the final silence or after one pass of a loop, without the intro.
// Playback never waits for it; it ends with the source's context. A fade after
// the loop is not applied: the package has no fade stage.
func (s *source) startScan() {
	s.scanDone = make(chan struct{})
	go func() {
		defer close(s.scanDone)
		st, err := scan.NewTuneStepper(s.mod.file, s.mod.song, s.mod.roms)
		if err != nil {
			return
		}
		cfg := scan.Config{ClockHz: s.mod.standard().Clock(), Models: s.mod.models()}
		res := scan.Scan(s.ctx, st, cfg)
		if res.Kind != scan.Unknown && res.Length > 0 {
			s.setLength(int64(math.Round(res.Length.Seconds() * float64(s.rate))))
		}
	}()
}

// WaitLength implements [LengthWaiter].
func (s *source) WaitLength(ctx context.Context) (time.Duration, bool) {
	if s.scanDone != nil {
		select {
		case <-s.scanDone:
		case <-ctx.Done():
		}
	}
	n, ok := s.FrameCount()
	if !ok {
		return 0, false
	}
	return time.Duration(float64(n) / float64(s.rate) * float64(time.Second)), true
}

// setLength makes the stream end after frames frames. It is safe to call
// while the source is read.
func (s *source) setLength(frames int64) { s.frames.Store(frames) }

func (s *source) PCMFormat() audio.Format { return s.format.Clone() }

// FrameCount reports the length in frames once it is known.
func (s *source) FrameCount() (int64, bool) {
	n := s.frames.Load()
	return n, n >= 0
}

func (s *source) ReadFrames(dst audio.Buffer[int32]) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	want := dst.Frames()
	if want == 0 {
		return 0, nil
	}
	if n := s.frames.Load(); n >= 0 {
		if s.pos >= n {
			return 0, io.EOF
		}
		want = int(min(int64(want), n-s.pos))
	}
	p := s.p
	for p.avail() < want {
		if err := s.ctx.Err(); err != nil {
			return 0, err
		}
		p.advance()
	}
	l, r := p.take(want)
	for i, v := range l {
		dst[0][i] = pcm16(v)
	}
	for i, v := range r {
		dst[1][i] = pcm16(v)
	}
	p.compact()
	s.pos += int64(want)
	return want, nil
}

// SeekFrame positions the source at a frame. A seek forward runs the tune
// without rendering up to the last second before the target, so
// it costs much less than playing. A seek backward starts the tune again.
// A frame past the length of a tune with a known length is the end.
func (s *source) SeekFrame(frame int64) error {
	if frame < 0 {
		return fmt.Errorf("sid: seek to negative frame %d", frame)
	}
	if n := s.frames.Load(); n >= 0 && frame >= n {
		s.pos = n
		return nil
	}
	warm := int64(s.rate * warmSeconds)
	from := max(frame-warm, 0)
	target := s.p.origin + uint64(math.Round(float64(from)*float64(s.p.clock)/float64(s.rate)))
	if from == 0 || target <= s.p.m.CPU().Cycles+16 {
		p, err := newPlayer(s.mod, s.rate, s.p.rs)
		if err != nil {
			return err
		}
		s.p = p
	}
	p := s.p
	if from > 0 {
		if err := p.fastForward(target, s.ctx.Err); err != nil {
			return err
		}
	}
	drop := int(frame - from)
	for p.avail() < drop {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		p.advance()
	}
	p.take(drop)
	p.compact()
	s.pos = frame
	return nil
}

// pcm16 rounds a sample to the nearest 16-bit value, clipping at the ends.
func pcm16(v float32) int32 {
	return int32(max(-32768, min(32767, math.Floor(float64(v)+0.5))))
}
