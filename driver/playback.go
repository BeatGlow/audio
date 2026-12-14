package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/BeatGlow/audio"
)

// ErrDropped reports that [Playback.Drop] discarded the frames of a write or
// drain that was in progress.
var ErrDropped = errors.New("driver: playback was dropped")

// ErrUnsupported reports that the host has no supported playback backend.
// Playback functions return it when the platform cannot open an output.
var ErrUnsupported = errors.New("driver: playback is unsupported on this platform")

// PlaybackOutput describes an output that can be selected for playback.
type PlaybackOutput struct {
	ID      string // Pass to [OpenPlayback].
	Name    string
	Default bool
}

// ListPlaybackOutputs reports the outputs exposed by the platform. On Linux,
// the list includes ALSA PCM names and configured plugins.
func ListPlaybackOutputs(ctx context.Context) ([]PlaybackOutput, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	outputs, err := listPlaybackOutputs(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(outputs, func(a, b PlaybackOutput) int {
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return outputs, nil
}

// Mixing selects who converts channels when the source layout is not the
// device layout.
type Mixing int

const (
	// MixAuto asks the backend to play the source layout and falls back to
	// the device layout, stereo and mono, converting with [audio.ConvertLayout].
	// A layout above stereo counts as accepted only when the backend reports
	// a position for every channel.
	MixAuto Mixing = iota
	// MixAudio opens the device layout, then stereo, then mono, and converts
	// every source with [audio.ConvertLayout].
	MixAudio
	// MixBackend opens the source layout or fails with [audio.ErrFormat].
	MixBackend
)

// Playback is an output device. OpenPlayback resolves the output and reads
// its layout without opening a stream. [Playback.Configure] or [Connect]
// opens the stream.
type Playback interface {
	// SetMixing selects the layout strategy for the next Configure.
	SetMixing(Mixing) error
	// DeviceLayout is the channel layout the device reports.
	DeviceLayout() audio.Layout
	// Configure opens the stream for format and reports the rate, layout and
	// encoding the device opened.
	// The first call fixes the format and an equal call changes nothing.
	// A different format reopens the stream, but only before any write or
	// after Drain or Drop. It closes the old stream before it opens the new
	// one, since some devices allow one open at a time. If the new format
	// fails to open, Configure returns the error and the Playback is left
	// unconfigured, as before the first Configure; a later Configure may
	// try again.
	Configure(format audio.Format) (audio.Format, error)
	// PCMFormat is the negotiated format, or the zero Format before Configure.
	PCMFormat() audio.Format
	// Drain waits for the device to play frames it already accepted.
	Drain() error
	// Close releases the device. Call Drain first to let queued audio finish.
	// It wakes a write or Drain that is blocked by Pause.
	Close() error

	// Pause stops output at once and keeps the queued frames, which play
	// after Resume. It causes no underrun. While paused, a write or Drain
	// blocks until Resume, Drop or Close. Pausing a paused playback does
	// nothing. Pause fails before Configure.
	Pause() error
	// Resume continues output after Pause. Resuming a playback that is not
	// paused does nothing.
	Resume() error
	// Drop discards every queued frame at once and ends a pause. The stream
	// stays open in the same format, and the next write starts playback
	// without waiting for older audio. A write or Drain that is in progress
	// when Drop runs returns [ErrDropped]. After Drop, Configure may change
	// the format.
	Drop() error
	// BufferFrames reports the device buffer and period of the open stream,
	// in frames at the rate of PCMFormat. The buffer bounds the delay that
	// Position reports. Both are zero before Configure.
	BufferFrames() (buffer, period int)
	// Position reports the frames played since Configure opened the stream
	// or since the last Drop, and delay, the time until a frame written now
	// is heard. Frames never decrease until the next Drop or reopen, and stay
	// fixed while paused. Before Configure it returns zero.
	Position() (frames int64, delay time.Duration, err error)
}

// backend is an output resolved by the platform.
type backend interface {
	layout() audio.Layout
	// open opens a stream for the format. The encoding selects the sample
	// type: 16-bit signed (int16), 24 or 32-bit signed (int32), or 32-bit
	// float (float32). Other encodings are refused.
	open(ctx context.Context, format audio.Format, timing playbackOptions) (stream, error)
}

// stream is an open backend stream.
type stream interface {
	audio.BlockSizeHint
	// PCMFormat is the format the backend opened.
	PCMFormat() audio.Format
	// BufferFrames is the opened buffer and period in frames.
	BufferFrames() (buffer, period int)
	// Sink is an [audio.Sink] of int16, int32 or float32, by the encoding.
	Sink() any
	// NamesChannels reports whether the backend names a channel position
	// for every channel of a layout it opened above stereo.
	NamesChannels() bool
	Drain() error
	Close() error
	// Pause, Resume, Drop and Position implement the methods of [Playback].
	// They are safe to call while a write or Drain is blocked.
	Pause() error
	Resume() error
	Drop() error
	Position() (int64, time.Duration, error)
}

// openBackend resolves id on the platform. Tests replace it.
var openBackend = platformBackend

var (
	float32Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	errClosed       = errors.New("driver: playback is closed")
)

type playback struct {
	ctx    context.Context
	dev    backend
	timing playbackOptions

	mu        sync.Mutex
	mixing    Mixing
	stream    stream
	requested audio.Format // The format Configure received.
	format    audio.Format // Negotiated rate and layout, with the requested encoding.
	encoding  audio.Encoding
	gen       uint64
	drops     uint64 // Counts Drop calls, so a write can tell it was dropped.
	paused    bool
	last      int64 // Last frames Position returned for the current stream.
	written   bool
	drained   bool
	closed    bool
}

// PlaybackOption configures [OpenPlayback].
type PlaybackOption func(*playbackOptions)

type playbackOptions struct {
	period, buffer time.Duration
}

// WithBufferTime requests a device buffer of d, the most audio the device
// holds ahead of what is heard. A larger buffer rides out longer stalls of
// the writer and adds delay. The default is 100 ms on ALSA; on Core Audio
// the default is four 512-frame queue buffers. The device rounds the size
// to one it supports, and the buffer holds at least two periods.
// [Playback.BufferFrames] reports what it opened.
func WithBufferTime(d time.Duration) PlaybackOption {
	return func(o *playbackOptions) { o.buffer = d }
}

// WithPeriodTime requests a period of d, the block of audio the device takes
// at a time. The default is 10 ms on ALSA and 512 frames on Core Audio. The
// device rounds it to a size it supports.
func WithPeriodTime(d time.Duration) PlaybackOption {
	return func(o *playbackOptions) { o.period = d }
}

// OpenPlayback resolves a [PlaybackOutput.ID] and reads the layout of the
// device. An empty or "default" id selects the system default. On Linux, a
// configured ALSA PCM name also works. OpenPlayback does not open the stream.
// The context governs the lifetime of playback. A nil context returns
// [audio.ErrNilContext]. Buffer and period sizes are taken at the rate the
// device opens, which can differ from the requested rate.
func OpenPlayback(ctx context.Context, id string, opts ...PlaybackOption) (Playback, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	var timing playbackOptions
	for _, o := range opts {
		o(&timing)
	}
	if timing.period < 0 || timing.buffer < 0 {
		return nil, fmt.Errorf("driver: negative period %v or buffer %v", timing.period, timing.buffer)
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if id == "default" {
		id = ""
	}
	dev, err := openBackend(ctx, id)
	if err != nil {
		return nil, err
	}
	p := newPlayback(ctx, dev)
	p.timing = timing
	return p, nil
}

func newPlayback(ctx context.Context, dev backend) *playback {
	return &playback{ctx: ctx, dev: dev}
}

func (p *playback) SetMixing(m Mixing) error {
	switch m {
	case MixAuto, MixAudio, MixBackend:
	default:
		return fmt.Errorf("driver: unknown mixing %d", int(m))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mixing = m
	return nil
}

func (p *playback) DeviceLayout() audio.Layout { return slices.Clone(p.dev.layout()) }

func (p *playback) PCMFormat() audio.Format {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.format.Clone()
}

// backendEncoding maps an encoding to the one the backend opens natively.
// Everything else opens as float32.
func backendEncoding(e audio.Encoding) audio.Encoding {
	switch e {
	case audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
		audio.Encoding{Kind: audio.SignedPCM, Bits: 32},
		float32Encoding:
		return e
	}
	return float32Encoding
}

// encodingPasses lists the encodings to open, in passes over the layouts.
// The first pass asks for the requested encoding, then F32. A hw: ALSA device
// opens only the encodings of its hardware, so when no layout opens, a second
// pass tries the integer encodings that remain, from the most precise down.
func encodingPasses(requested audio.Encoding) [][]audio.Encoding {
	first := []audio.Encoding{backendEncoding(requested)}
	if first[0] != float32Encoding {
		first = append(first, float32Encoding)
	}
	var second []audio.Encoding
	for _, e := range []audio.Encoding{
		{Kind: audio.SignedPCM, Bits: 32},
		{Kind: audio.SignedPCM, Bits: 24},
		{Kind: audio.SignedPCM, Bits: 16},
	} {
		if !slices.Contains(first, e) {
			second = append(second, e)
		}
	}
	return [][]audio.Encoding{first, second}
}

func (p *playback) Configure(format audio.Format) (audio.Format, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return audio.Format{}, errClosed
	}
	if err := context.Cause(p.ctx); err != nil {
		return audio.Format{}, err
	}
	if err := validateRequest(format); err != nil {
		return audio.Format{}, err
	}
	if p.stream != nil {
		if format.Equal(p.requested) || format.Equal(p.format) {
			return p.format.Clone(), nil
		}
		if p.written && !p.drained {
			return audio.Format{}, errors.New("driver: playback format cannot change after writes until Drain")
		}
	}
	if p.stream != nil {
		// Close first: a device that allows one open at a time, such as an
		// ALSA hw: PCM, refuses a second open while the old stream holds it.
		old := p.stream
		p.unconfigure()
		if err := old.Close(); err != nil {
			return audio.Format{}, err
		}
	}
	next, got, err := p.negotiate(format)
	if err != nil {
		return audio.Format{}, err
	}
	p.stream = next
	p.requested = format.Clone()
	p.encoding = got.Encoding
	p.format = audio.Format{RateHz: got.RateHz, Layout: slices.Clone(got.Layout), Encoding: got.Encoding}
	p.gen++
	p.written, p.drained, p.paused, p.last = false, false, false, 0
	return p.format.Clone(), nil
}

// unconfigure drops the stream and the state that belongs to it, so that a
// failed reopen leaves p as it is before the first Configure. Sinks of the
// old stream see the new generation.
func (p *playback) unconfigure() {
	p.stream = nil
	p.requested, p.format, p.encoding = audio.Format{}, audio.Format{}, audio.Encoding{}
	p.gen++
	p.written, p.drained, p.paused, p.last = false, false, false, 0
}

func validateRequest(format audio.Format) error {
	probe := format
	probe.Encoding = float32Encoding
	if err := audio.ValidateFormat[float32](probe); err != nil {
		return err
	}
	if k := format.Encoding.Kind; k < audio.SignedPCM || k > audio.FloatPCM || format.Encoding.Bits <= 0 {
		return fmt.Errorf("%w: invalid encoding %+v", audio.ErrFormat, format.Encoding)
	}
	return nil
}

// layoutCandidates lists the layouts to request, in order.
func (p *playback) layoutCandidates(source audio.Layout) []audio.Layout {
	var list []audio.Layout
	add := func(l audio.Layout) {
		if len(l) == 0 || slices.ContainsFunc(list, func(o audio.Layout) bool { return slices.Equal(o, l) }) {
			return
		}
		if slices.Equal(l, source) || audio.CanConvertLayout(source, l) {
			list = append(list, l)
		}
	}
	switch p.mixing {
	case MixBackend:
		return []audio.Layout{source}
	case MixAudio:
		add(p.dev.layout())
	default:
		add(source)
		add(p.dev.layout())
	}
	add(audio.StereoLayout)
	add(audio.MonoLayout)
	return list
}

// accepts reports whether an opened stream is usable for the candidate.
func (p *playback) accepts(source, candidate audio.Layout, s stream) bool {
	got := s.PCMFormat().Layout
	if len(got) != len(candidate) {
		return false
	}
	if p.mixing == MixBackend {
		return len(got) == len(source) && !slices.ContainsFunc(source, func(c audio.Channel) bool { return !slices.Contains(got, c) })
	}
	if !slices.Equal(got, source) && !audio.CanConvertLayout(source, got) {
		return false
	}
	return p.mixing != MixAuto || len(got) <= 2 || s.NamesChannels()
}

// negotiate opens the first acceptable stream. The caller holds p.mu.
func (p *playback) negotiate(format audio.Format) (stream, audio.Format, error) {
	lastErr := fmt.Errorf("%w: no usable playback layout for %v", audio.ErrFormat, format.Layout)
	for _, encodings := range encodingPasses(format.Encoding) {
		if s, got, err, ok := p.negotiatePass(format, encodings, &lastErr); ok {
			return s, got, err
		}
	}
	if p.mixing == MixBackend {
		lastErr = fmt.Errorf("%w: playback refused layout %v: %w", audio.ErrFormat, format.Layout, lastErr)
	}
	return nil, audio.Format{}, lastErr
}

// negotiatePass tries each layout with encodings. ok reports a result to
// return: an opened stream or a fatal error.
func (p *playback) negotiatePass(format audio.Format, encodings []audio.Encoding, lastErr *error) (stream, audio.Format, error, bool) {
	for _, layout := range p.layoutCandidates(format.Layout) {
		for _, encoding := range encodings {
			s, err := p.dev.open(p.ctx, audio.Format{RateHz: format.RateHz, Layout: layout, Encoding: encoding}, p.timing)
			if err != nil {
				if cause := context.Cause(p.ctx); cause != nil {
					return nil, audio.Format{}, cause, true
				}
				*lastErr = err
				continue
			}
			if !p.accepts(format.Layout, layout, s) {
				*lastErr = fmt.Errorf("%w: playback refused layout %v", audio.ErrFormat, layout)
				if err := s.Close(); err != nil {
					return nil, audio.Format{}, err, true
				}
				break
			}
			return s, s.PCMFormat(), nil, true
		}
	}
	return nil, audio.Format{}, nil, false
}

func (p *playback) Drain() error {
	p.mu.Lock()
	s, closed, drops := p.stream, p.closed, p.drops
	p.mu.Unlock()
	if closed {
		return errClosed
	}
	if s == nil {
		return nil
	}
	if err := s.Drain(); err != nil {
		return p.dropped(drops, err)
	}
	p.mu.Lock()
	p.drained = true
	p.mu.Unlock()
	return nil
}

func (p *playback) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	s := p.stream
	p.stream = nil
	p.gen++
	if s == nil {
		return nil
	}
	return s.Close()
}

// configured returns the open stream. The caller holds p.mu.
func (p *playback) configured() (stream, error) {
	switch {
	case p.closed:
		return nil, errClosed
	case p.stream == nil:
		return nil, fmt.Errorf("%w: playback is not configured", audio.ErrFormat)
	}
	return p.stream, nil
}

func (p *playback) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.configured()
	if err != nil || p.paused {
		return err
	}
	if err := s.Pause(); err != nil {
		return err
	}
	p.paused = true
	return nil
}

func (p *playback) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.configured()
	if err != nil || !p.paused {
		return err
	}
	if err := s.Resume(); err != nil {
		return err
	}
	p.paused = false
	return nil
}

func (p *playback) Drop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.configured()
	if err != nil {
		return err
	}
	// Count the drop first: a write that wakes with an error once the
	// backend drops must see it.
	p.drops++
	if err := s.Drop(); err != nil {
		return err
	}
	p.paused, p.last = false, 0
	// Nothing is queued any more, so the format may change.
	p.drained = true
	return nil
}

func (p *playback) BufferFrames() (buffer, period int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream == nil {
		return 0, 0
	}
	return p.stream.BufferFrames()
}

func (p *playback) Position() (int64, time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, 0, errClosed
	}
	if p.stream == nil {
		return 0, 0, nil
	}
	frames, delay, err := p.stream.Position()
	if err != nil {
		return 0, 0, err
	}
	p.last = max(p.last, frames)
	return p.last, max(delay, 0), nil
}

// dropped replaces err with [ErrDropped] when Drop ran after the operation
// that failed with err began at drop count drops.
func (p *playback) dropped(drops uint64, err error) error {
	if err == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.drops != drops {
		return fmt.Errorf("%w: %w", ErrDropped, err)
	}
	return err
}

// beginWrite checks that a sink of generation gen is current, records that
// the stream has received audio and returns the drop count.
func (p *playback) beginWrite(gen uint64) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.configured(); err != nil {
		return 0, err
	}
	if p.gen != gen {
		return 0, fmt.Errorf("%w: playback was reconfigured", audio.ErrFormat)
	}
	p.written, p.drained = true, false
	return p.drops, nil
}

// current returns the stream state a new sink needs.
func (p *playback) current() (stream, audio.Format, audio.Encoding, uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.closed:
		return nil, audio.Format{}, audio.Encoding{}, 0, errClosed
	case p.stream == nil:
		return nil, audio.Format{}, audio.Encoding{}, 0, fmt.Errorf("%w: playback is not configured", audio.ErrFormat)
	}
	return p.stream, p.format.Clone(), p.encoding, p.gen, nil
}

func asPlayback(p Playback) (*playback, error) {
	pb, ok := p.(*playback)
	if !ok || pb == nil {
		return nil, fmt.Errorf("%w: playback must come from OpenPlayback", audio.ErrFormat)
	}
	return pb, nil
}

// PlaybackSource converts source to the layout and rate that p negotiated,
// with [audio.ConvertLayout] and [audio.ResampleSource]. A source that
// already has them is returned unchanged. Use it for a second stream on a
// configured device. It fails when p is not configured.
func PlaybackSource[T audio.Sample](p Playback, source audio.Source[T]) (audio.Source[T], error) {
	if source == nil || p == nil {
		return nil, fmt.Errorf("%w: playback conversion requires a source and a device", audio.ErrFormat)
	}
	format := p.PCMFormat()
	if format.RateHz == 0 {
		return nil, fmt.Errorf("%w: playback is not configured", audio.ErrFormat)
	}
	converted, err := audio.ConvertLayout(source, format.Layout)
	if err != nil {
		return nil, err
	}
	return audio.ResampleSource(converted, format.RateHz)
}

// Connect configures p for the format of source when it has none yet, and
// returns source converted to the negotiated layout and rate with a sink for
// the device. The sink reports the negotiated rate and layout and the encoding
// of source, so pass both to [audio.NewMixer]. When the device accepted
// everything, source is returned unchanged.
func Connect[T audio.Sample](p Playback, source audio.Source[T]) (audio.Source[T], audio.Sink[T], error) {
	if source == nil || p == nil {
		return nil, nil, fmt.Errorf("%w: playback connection requires a source and a device", audio.ErrFormat)
	}
	pb, err := asPlayback(p)
	if err != nil {
		return nil, nil, err
	}
	in := source.PCMFormat()
	if err := audio.ValidateFormat[T](in); err != nil {
		return nil, nil, err
	}
	if pb.PCMFormat().RateHz == 0 {
		if _, err := pb.Configure(in); err != nil {
			return nil, nil, err
		}
	}
	converted, err := PlaybackSource(p, source)
	if err != nil {
		return nil, nil, err
	}
	s, format, backendEnc, gen, err := pb.current()
	if err != nil {
		return nil, nil, err
	}
	format.Encoding = in.Encoding
	sink, err := newSink[T](pb, s, format, backendEnc, gen)
	if err != nil {
		return nil, nil, err
	}
	return converted, sink, nil
}
