package sequencer

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// DefaultRateHz is the render rate used when none is requested.
const DefaultRateHz = 48000

// New returns a sequencer for a module format. probe inspects up to size bytes
// from the start of the input, and must validate the header. load reads the
// module from its beginning. newReplay supplies the replay and its
// configuration, and metadata reads tags from the loaded module. Pass nil
// for metadata when the format supplies no tags. It panics if size is below 1
// or probe, load or newReplay is nil.
func New[M any, R Replay](
	name string, extensions []string, size int, probe func([]byte) bool,
	load func(io.Reader) (*M, error),
	newReplay func(*M) (R, ReplayConfig[int32], error),
	metadata func(*M) tag.Metadata,
) media.Sequencer {
	if size < 1 || probe == nil || load == nil || newReplay == nil {
		panic("sequencer: invalid sequencer " + name)
	}
	return &format[M, R]{name, slices.Clone(extensions), size, probe, load, newReplay, metadata}
}

type format[M any, R Replay] struct {
	name       string
	extensions []string
	size       int
	probe      func([]byte) bool
	load       func(io.Reader) (*M, error)
	newReplay  func(*M) (R, ReplayConfig[int32], error)
	metadata   func(*M) tag.Metadata
}

func (f *format[M, R]) Name() string         { return f.name }
func (f *format[M, R]) Extensions() []string { return slices.Clone(f.extensions) }

func (f *format[M, R]) Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	n := int64(f.size)
	if size >= 0 && size < n {
		n = size
	}
	head := make([]byte, n)
	got, err := r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return f.probe(head[:got]), nil
}

func (f *format[M, R]) Load(ctx context.Context, r io.Reader, o media.LoadOptions) (media.Module, error) {
	if o.TrackSelected {
		return nil, fmt.Errorf("%w: %s", media.ErrTrackSelectionUnsupported, f.name)
	}
	loaded, err := f.load(NewContextReader(ctx, r))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("sequencer: open %s: %w", f.name, err)
	}
	var meta tag.Metadata
	if f.metadata != nil {
		meta = f.metadata(loaded)
	}
	return &module[M, R]{format: f, loaded: loaded, meta: meta}, nil
}

type module[M any, R Replay] struct {
	format *format[M, R]
	loaded *M
	meta   tag.Metadata
}

func (m *module[M, R]) Metadata() tag.Metadata { return m.meta }

func (m *module[M, R]) NewSource(ctx context.Context, rateHz int) (audio.Source[int32], error) {
	name := m.format.name
	replay, settings, err := m.format.newReplay(m.loaded)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("sequencer: configure %s replay: %w", name, err)
	}
	rate := rateHz
	if rate == 0 {
		rate = DefaultRateHz
	}
	output := audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	settings.StopAtOrderLoop = true
	player, err := NewReplayPlayer(output, ctxReplay{ctx, replay}, settings)
	if err != nil && rate != DefaultRateHz {
		output.RateHz = DefaultRateHz
		player, err = NewReplayPlayer(output, ctxReplay{ctx, replay}, settings)
	}
	if err != nil {
		return nil, fmt.Errorf("sequencer: open %s at %d Hz: %w", name, output.RateHz, err)
	}
	return &source{ctx: ctx, name: name, player: player, format: output}, nil
}

// source renders a module. It holds a terminal error until a seek, as the
// block that ended the module was already returned.
type source struct {
	ctx      context.Context
	name     string
	player   *Player[int32]
	format   audio.Format
	terminal error
}

func (s *source) PCMFormat() audio.Format { return s.format.Clone() }

func (s *source) ReadFrames(dst audio.Buffer[int32]) (int, error) {
	if s.player == nil {
		return 0, io.ErrClosedPipe
	}
	if s.terminal != nil {
		return 0, s.terminal
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.player.ReadFrames(dst)
	err = wrap("replay", s.name, err)
	if n > 0 {
		s.terminal = err
		return n, nil
	}
	s.terminal = err
	return 0, err
}

// SeekFrame positions the source at a frame.
func (s *source) SeekFrame(frame int64) error {
	if s.player == nil {
		return io.ErrClosedPipe
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.terminal = nil
	return wrap("seek", s.name, s.player.SeekFrame(frame))
}

// Close releases the player.
func (s *source) Close() error {
	s.player = nil
	return nil
}

func wrap(operation, name string, err error) error {
	switch err {
	case nil, io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	default:
		return fmt.Errorf("sequencer: %s %s: %w", operation, name, err)
	}
}

// NewContextReader returns a reader that reads from r and returns ctx's
// error instead once ctx is done.
func NewContextReader(ctx context.Context, r io.Reader) io.Reader {
	return contextReader{ctx, r}
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

type ctxReplay struct {
	ctx context.Context
	Replay
}

func (r ctxReplay) StepTick(tick *TickContext) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return r.Replay.StepTick(tick)
}
