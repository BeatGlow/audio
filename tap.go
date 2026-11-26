package audio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const maxTapBatchFrames = TapSampleRate

// Tap shares one ALSA tap and bounded PCM history across consumers.
// Its mutex protects the session, demand, history, and subscription publisher.
type Tap struct {
	ctx  context.Context
	open func(context.Context) (captureTap, error)

	mu     sync.Mutex
	active *tapSession
	cancel context.CancelFunc
	done   chan struct{}
	closed bool

	// The extra block preserves complete batches ending before the latest sample.
	history     [maxTapBatchFrames + TapBlockFrames]StereoSample
	next, count int
	end, epoch  uint64
}

type captureTap interface {
	Blocks() <-chan TapBlock
	Close() error
}

// TapSession is a reader and stream scoped to one active consumer at a time.
type TapSession struct {
	pcm *Tap
}

type tapSession struct {
	consumer *TapSession
	ctx      context.Context
	stop     func() bool
	reader   bool
	sub      *tapSubscription
}

type tapSubscription struct {
	ctx     context.Context
	stop    func() bool
	batches chan StreamBatch
	size    uint64
	first   uint64
}

var (
	_ TapReader = (*TapSession)(nil)
	_ Stream    = (*TapSession)(nil)
)

// OpenTap creates a demand-driven source for the 48 kHz stereo ALSA tap.
// Capture starts on the first read or subscription in an active session.
// Canceling ctx stops capture and ends the active subscription.
func OpenTap(ctx context.Context) *Tap {
	return newTap(ctx, func(ctx context.Context) (captureTap, error) {
		return openTapCapture(ctx)
	})
}

func newTap(ctx context.Context, open func(context.Context) (captureTap, error)) *Tap {
	return &Tap{ctx: ctx, open: open, epoch: 1}
}

// NewSession returns a stable reader and stream for one consumer.
func (p *Tap) NewSession() *TapSession {
	return &TapSession{pcm: p}
}

// Resume activates this session and suspends the previously active session.
func (a *TapSession) Resume(ctx context.Context) {
	p := a.pcm
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.ctx.Err() != nil || ctx.Err() != nil {
		return
	}
	p.suspendLocked(p.active)
	session := &tapSession{consumer: a, ctx: ctx}
	session.stop = context.AfterFunc(ctx, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.suspendLocked(session)
	})
	p.active = session
}

// Suspend releases this session's capture demand and closes its stream.
func (a *TapSession) Suspend() {
	p := a.pcm
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active != nil && p.active.consumer == a {
		p.suspendLocked(p.active)
	}
}

func (p *Tap) suspendLocked(session *tapSession) {
	if session == nil || session != p.active {
		return
	}
	session.stop()
	p.closeSubscriptionLocked(session, session.sub)
	p.active = nil
	p.stopCaptureLocked()
}

func (a *TapSession) currentLocked() *tapSession {
	p := a.pcm
	session := p.active
	if p.ctx.Err() != nil || session == nil || session.consumer != a || session.ctx.Err() != nil {
		return nil
	}
	return session
}

// ReadLatest copies recent frames and requests capture while the session is active.
func (a *TapSession) ReadLatest(dst []StereoSample) int {
	if len(dst) == 0 {
		return 0
	}
	p := a.pcm
	p.mu.Lock()
	defer p.mu.Unlock()
	session := a.currentLocked()
	if session == nil {
		return 0
	}
	session.reader = true
	p.startCaptureLocked()
	n := min(len(dst), p.count)
	p.copyEndingAtLocked(dst[:n], p.end)
	return n
}

// Subscribe requests capture and streams batches while the session is active.
func (a *TapSession) Subscribe(ctx context.Context, framesPerBatch int) (<-chan StreamBatch, error) {
	if framesPerBatch < 1 || framesPerBatch > maxTapBatchFrames {
		return nil, fmt.Errorf("PCM batch size %d is outside 1–%d", framesPerBatch, maxTapBatchFrames)
	}
	p := a.pcm
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session := a.currentLocked()
	if session == nil {
		return nil, errors.New("PCM subscription requires an active tap session")
	}
	if session.sub != nil {
		if session.sub.ctx.Err() == nil {
			return nil, errors.New("tap session already has a PCM subscription")
		}
		p.closeSubscriptionLocked(session, session.sub)
	}
	// One capture wakeup can publish several batches before the consumer runs.
	batchCapacity := (tapBufferFrames-1)/max(framesPerBatch, TapBlockFrames) + 1
	sub := &tapSubscription{
		ctx: ctx, batches: make(chan StreamBatch, batchCapacity),
		size: uint64(framesPerBatch), first: p.end,
	}
	sub.stop = context.AfterFunc(ctx, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.closeSubscriptionLocked(session, sub)
		if p.active == session && !p.hasDemandLocked() {
			p.stopCaptureLocked()
		}
	})
	session.sub = sub
	p.startCaptureLocked()
	return sub.batches, nil
}

// Epoch identifies the current capture generation. It advances when history
// is invalidated, including during retries before new samples arrive.
func (a *TapSession) Epoch() uint64 {
	p := a.pcm
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.epoch
}

func (p *Tap) closeSubscriptionLocked(session *tapSession, sub *tapSubscription) {
	if sub == nil || session.sub != sub {
		return
	}
	session.sub = nil
	sub.stop()
	sub.discardBatches()
	close(sub.batches)
}

func (s *tapSubscription) discardBatches() {
	for {
		select {
		case <-s.batches:
		default:
			return
		}
	}
}

func (p *Tap) hasDemandLocked() bool {
	s := p.active
	return !p.closed && p.ctx.Err() == nil && s != nil && s.ctx.Err() == nil &&
		(s.reader || s.sub != nil && s.sub.ctx.Err() == nil)
}

func (p *Tap) startCaptureLocked() {
	if p.done != nil || !p.hasDemandLocked() {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.cancel = cancel
	p.done = make(chan struct{})
	go p.capture(ctx)
}

func (p *Tap) stopCaptureLocked() {
	if p.cancel != nil {
		p.cancel()
	}
	p.resetHistoryLocked()
}

func (p *Tap) resetHistoryLocked() {
	p.next, p.count, p.end = 0, 0, 0
	p.epoch++
	if p.active != nil {
		if sub := p.active.sub; sub != nil {
			sub.first = 0
			sub.discardBatches()
		}
	}
}

// Close stops capture and waits for the ALSA handle to close.
func (p *Tap) Close() {
	p.mu.Lock()
	p.closed = true
	p.suspendLocked(p.active)
	done := p.done
	p.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (p *Tap) capture(ctx context.Context) {
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.ctx.Err() != nil {
			p.suspendLocked(p.active)
		}
		p.cancel()
		close(p.done)
		p.cancel, p.done = nil, nil
		p.startCaptureLocked()
	}()

	for ctx.Err() == nil {
		tap, err := p.open(ctx)
		if err == nil {
			for block := range tap.Blocks() {
				p.mu.Lock()
				if ctx.Err() == nil && p.hasDemandLocked() {
					p.publishLocked(block)
				}
				p.mu.Unlock()
			}
			err = tap.Close()
		}
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		if ctx.Err() == nil {
			p.resetHistoryLocked()
		}
		p.mu.Unlock()
		if err != nil {
			slog.Warn("PCM tap stopped", "error", err)
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (p *Tap) publishLocked(block TapBlock) {
	first := (block.Sequence - 1) * TapBlockFrames
	if first != p.end {
		p.next, p.count = 0, 0
		if sub := p.active.sub; sub != nil {
			sub.first = first
			sub.discardBatches()
		}
	}
	frames := block.Samples[:block.Frames]
	copied := copy(p.history[p.next:], frames)
	copy(p.history[:], frames[copied:])
	p.next = (p.next + len(frames)) % len(p.history)
	p.end = first + uint64(block.Frames)
	p.count = min(p.count+block.Frames, len(p.history))
	sub := p.active.sub
	if sub == nil || sub.ctx.Err() != nil || p.end-sub.first < sub.size {
		return
	}
	complete := (p.end - sub.first) / sub.size
	if capacity := uint64(cap(sub.batches)); complete > capacity {
		sub.first += (complete - capacity) * sub.size
	}
	for p.end-sub.first >= sub.size {
		end := sub.first + sub.size
		samples := make([]StereoSample, sub.size)
		p.copyEndingAtLocked(samples, end)
		batch := StreamBatch{Frames: samples, Epoch: p.epoch, FirstFrame: sub.first}
		sub.first = end
		select {
		case sub.batches <- batch:
		default:
			select {
			case <-sub.batches:
			default:
			}
			sub.batches <- batch
		}
	}
}

func (p *Tap) copyEndingAtLocked(dst []StereoSample, end uint64) {
	lag := int(p.end - end)
	first := (p.next - lag - len(dst) + len(p.history)) % len(p.history)
	n := copy(dst, p.history[first:])
	copy(dst[n:], p.history[:first])
}
