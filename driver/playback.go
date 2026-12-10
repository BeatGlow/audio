package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/BeatGlow/audio"
)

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
	// after Drain.
	Configure(format audio.Format) (audio.Format, error)
	// PCMFormat is the negotiated format, or the zero Format before Configure.
	PCMFormat() audio.Format
	// Drain waits for the device to play frames it already accepted.
	Drain() error
	// Close releases the device. Call Drain first to let queued audio finish.
	Close() error
}

// backend is an output resolved by the platform.
type backend interface {
	layout() audio.Layout
	// open opens a stream for the format. The encoding selects the sample
	// type: 16-bit signed (int16), 24 or 32-bit signed (int32), or 32-bit
	// float (float32). Other encodings are refused.
	open(ctx context.Context, format audio.Format) (stream, error)
}

// stream is an open backend stream.
type stream interface {
	audio.BlockSizeHint
	// PCMFormat is the format the backend opened.
	PCMFormat() audio.Format
	// Sink is an [audio.Sink] of int16, int32 or float32, by the encoding.
	Sink() any
	// ReportsPositions reports whether the backend names a channel position
	// for every channel of a layout it opened above stereo.
	ReportsPositions() bool
	Drain() error
	Close() error
}

// openBackend resolves id on the platform. Tests replace it.
var openBackend = platformBackend

var (
	float32Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	errClosed       = errors.New("driver: playback is closed")
)

type playback struct {
	ctx context.Context
	dev backend

	mu        sync.Mutex
	mixing    Mixing
	stream    stream
	requested audio.Format // The format Configure received.
	format    audio.Format // Negotiated rate and layout, with the requested encoding.
	encoding  audio.Encoding
	gen       uint64
	written   bool
	drained   bool
	closed    bool
}

// OpenPlayback resolves a [PlaybackOutput.ID] and reads the layout of the
// device. An empty or "default" id selects the system default. On Linux, a
// configured ALSA PCM name also works. OpenPlayback does not open the stream.
// The context governs the lifetime of playback. A nil context returns
// [audio.ErrNilContext].
func OpenPlayback(ctx context.Context, id string) (Playback, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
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
	return newPlayback(ctx, dev), nil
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
	next, got, err := p.negotiate(format)
	if err != nil {
		return audio.Format{}, err
	}
	if p.stream != nil {
		old := p.stream
		p.stream = nil
		if err := old.Close(); err != nil {
			return audio.Format{}, errors.Join(err, next.Close())
		}
	}
	p.stream = next
	p.requested = format.Clone()
	p.encoding = got.Encoding
	p.format = audio.Format{RateHz: got.RateHz, Layout: slices.Clone(got.Layout), Encoding: got.Encoding}
	p.gen++
	p.written, p.drained = false, false
	return p.format.Clone(), nil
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
	return p.mixing != MixAuto || len(got) <= 2 || s.ReportsPositions()
}

// negotiate opens the first acceptable stream. The caller holds p.mu.
func (p *playback) negotiate(format audio.Format) (stream, audio.Format, error) {
	native := backendEncoding(format.Encoding)
	encodings := []audio.Encoding{native}
	if native != float32Encoding {
		encodings = append(encodings, float32Encoding)
	}
	lastErr := fmt.Errorf("%w: no usable playback layout for %v", audio.ErrFormat, format.Layout)
	for _, layout := range p.layoutCandidates(format.Layout) {
		for _, encoding := range encodings {
			s, err := p.dev.open(p.ctx, audio.Format{RateHz: format.RateHz, Layout: layout, Encoding: encoding})
			if err != nil {
				if cause := context.Cause(p.ctx); cause != nil {
					return nil, audio.Format{}, cause
				}
				lastErr = err
				continue
			}
			if !p.accepts(format.Layout, layout, s) {
				lastErr = fmt.Errorf("%w: playback refused layout %v", audio.ErrFormat, layout)
				if err := s.Close(); err != nil {
					return nil, audio.Format{}, err
				}
				break
			}
			got := s.PCMFormat()
			return s, got, nil
		}
	}
	if p.mixing == MixBackend {
		lastErr = fmt.Errorf("%w: playback refused layout %v: %w", audio.ErrFormat, format.Layout, lastErr)
	}
	return nil, audio.Format{}, lastErr
}

func (p *playback) Drain() error {
	p.mu.Lock()
	s, closed := p.stream, p.closed
	p.mu.Unlock()
	if closed {
		return errClosed
	}
	if s == nil {
		return nil
	}
	if err := s.Drain(); err != nil {
		return err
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

// beginWrite checks that a sink of generation gen is current and records
// that the stream has received audio.
func (p *playback) beginWrite(gen uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.closed:
		return errClosed
	case p.stream == nil:
		return fmt.Errorf("%w: playback is not configured", audio.ErrFormat)
	case p.gen != gen:
		return fmt.Errorf("%w: playback was reconfigured", audio.ErrFormat)
	}
	p.written, p.drained = true, false
	return nil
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
