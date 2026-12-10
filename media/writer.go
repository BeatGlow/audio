package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"

	"github.com/BeatGlow/audio"
)

// Writer encodes typed planar PCM with a codec and stores the packets in a
// container. Serialize its calls. The caller owns the destination and should
// check Close before using the output.
//
// Writer validates the format
// and options before it writes, checks every input buffer, reports the
// accepted prefix of a short write, enforces a declared frame count, stores a
// terminal error, and checks the context before each write and seek. A
// destination that implements io.WriteSeeker stays seekable for the muxer.
type Writer[T audio.Sample] struct {
	enc *encoder[T]
}

var _ audio.Sink[int32] = (*Writer[int32])(nil)

// NewWriter opens codec and c at the current position of w. The format
// describes the PCM input exactly. It checks that c accepts the codec before
// it opens anything. The context is checked before writes and seeks, but the
// caller controls cancellation of an already blocked destination operation.
func NewWriter[T audio.Sample](
	ctx context.Context, w io.Writer, c MuxContainer, codec EncodeCodec, pcm audio.Format, o ...WriterOption,
) (*Writer[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if isNil(w) || isNil(c) || isNil(codec) {
		return nil, errors.New("media: writer requires a writer, container and codec")
	}
	var cfg writerConfig
	for _, option := range o {
		if option == nil {
			return nil, errors.New("media: nil writer option")
		}
		if err := option(&cfg); err != nil {
			return nil, err
		}
	}
	if !c.Accepts(codec.ID()) {
		return nil, fmt.Errorf("%w: container %s does not hold codec %s", ErrUnsupported, c.Name(), codec.ID())
	}
	if err := audio.ValidateFormat[T](pcm); err != nil {
		return nil, err
	}
	frames := int64(-1)
	if cfg.framesKnown {
		frames = cfg.frames
	}
	spec := writerSpec{c: c, codec: codec, cfg: cfg, pcm: pcm.Clone()}
	enc, err := newEncoder[T](ctx, w, pcm, frames, spec.open)
	if err != nil {
		return nil, fmt.Errorf("media: open %s/%s: %w", c.Name(), codec.ID(), err)
	}
	return &Writer[T]{enc: enc}, nil
}

// PCMFormat returns an independent copy of the accepted PCM format.
func (w *Writer[T]) PCMFormat() audio.Format { return w.enc.PCMFormat() }

// WriteFrames consumes read-only channel planes and returns the accepted frame
// count. After a short write with a nil error, retry the unwritten suffix.
// Format and frame count errors from the input can be corrected and retried.
func (w *Writer[T]) WriteFrames(src audio.Buffer[T]) (int, error) { return w.enc.WriteFrames(src) }

// Close flushes the encoder, finishes the file with the encoder's final
// stream description and releases both. Repeated calls return the stored
// result. The destination remains open.
func (w *Writer[T]) Close() error { return w.enc.Close() }

// Abort releases the encoder and muxer without finishing the file. Repeated
// calls return the stored cleanup result. The destination remains open.
func (w *Writer[T]) Abort() error { return w.enc.Abort() }

// rewritesConfig reports whether the container stores a final Config.
func rewritesConfig(c MuxContainer) bool {
	r, ok := c.(ConfigRewriter)
	return ok && r.RewritesConfig()
}

func seekable(w io.Writer) bool {
	_, ok := w.(io.Seeker)
	return ok
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	}
	return false
}

// writerSpec opens the packet encoder and the muxer behind a Writer.
type writerSpec struct {
	c     MuxContainer
	codec EncodeCodec
	cfg   writerConfig
	pcm   audio.Format
}

func (s writerSpec) open(ctx context.Context, dst io.Writer) (encodeBackend, error) {
	pcm := s.pcm
	enc, err := s.codec.NewEncoder(ctx, pcm, EncodeOptions{
		Frames: s.cfg.frames, FramesKnown: s.cfg.framesKnown, Metadata: s.cfg.metadata, Strict: s.cfg.strict,
		FinalConfig: rewritesConfig(s.c) && seekable(dst),
	})
	if err != nil {
		return nil, err
	}
	if isNil(enc) {
		return nil, fmt.Errorf("media: codec %s returned a nil encoder", s.codec.ID())
	}
	fail := func(err error, mux Muxer) (encodeBackend, error) {
		if mux != nil {
			err = errors.Join(err, mux.Abort())
		}
		return nil, errors.Join(err, enc.Close())
	}
	stream := enc.Stream()
	planes, err := s.planeOrder(stream, len(pcm.Layout))
	if err != nil {
		return fail(err, nil)
	}
	mux, err := s.c.NewMuxer(ctx, dst, MuxOptions{
		Frames: s.cfg.frames, FramesKnown: s.cfg.framesKnown, Metadata: s.cfg.metadata, Strict: s.cfg.strict,
	})
	if err != nil {
		return fail(err, nil)
	}
	if isNil(mux) {
		return fail(fmt.Errorf("media: container %s returned a nil muxer", s.c.Name()), nil)
	}
	index, err := mux.AddStream(stream)
	if err != nil {
		return fail(err, mux)
	}
	switch kind := pcm.Encoding.Kind; {
	case kind == audio.SignedPCM:
		return newMuxBackend[int32](enc, mux, index, planes), nil
	case kind == audio.UnsignedPCM:
		return newMuxBackend[uint32](enc, mux, index, planes), nil
	case pcm.Encoding.Bits == 32:
		return newMuxBackend[float32](enc, mux, index, planes), nil
	default:
		return newMuxBackend[float64](enc, mux, index, planes), nil
	}
}

// planeOrder returns the stored plane order for the codec in the container,
// or nil when the layout order is kept.
func (s writerSpec) planeOrder(stream Stream, channels int) ([]int, error) {
	for _, m := range Mappings(s.c.Name()) {
		if m.Codec() != s.codec.ID() {
			continue
		}
		_, planes, err := m.Describe(stream)
		if err != nil {
			return nil, err
		}
		if len(planes) == 0 {
			return nil, nil
		}
		seen := make([]bool, channels)
		for _, p := range planes {
			if p < 0 || p >= channels || seen[p] {
				return nil, fmt.Errorf("media: mapping %s/%s gives an invalid plane order %v for %d channels",
					m.Container(), m.Codec(), planes, channels)
			}
			seen[p] = true
		}
		if len(planes) != channels {
			return nil, fmt.Errorf("media: mapping %s/%s gives %d planes for %d channels",
				m.Container(), m.Codec(), len(planes), channels)
		}
		return planes, nil
	}
	return nil, nil
}

// muxBackend feeds blocks to the packet encoder and its packets to the muxer.
type muxBackend[U audio.Sample] struct {
	enc      PacketEncoder
	mux      Muxer
	index    int
	planes   []int
	view     audio.Buffer[U]
	viewBox  audio.Block // view boxed once. Boxing a slice allocates.
	emit     func(Packet) error
	finished bool
	closed   bool
}

func newMuxBackend[U audio.Sample](enc PacketEncoder, mux Muxer, index int, planes []int) *muxBackend[U] {
	b := &muxBackend[U]{enc: enc, mux: mux, index: index, planes: planes}
	b.emit = func(p Packet) error {
		p.Stream = b.index
		return b.mux.WritePacket(p)
	}
	return b
}

func (b *muxBackend[U]) WriteFrames(src audio.Buffer[U]) (int, error) {
	if b.planes != nil {
		if b.view == nil {
			b.view = make(audio.Buffer[U], len(b.planes))
			b.viewBox = b.view
		}
		for i, p := range b.planes {
			b.view[i] = src[p]
		}
		return b.encode(b.viewBox, src.Frames())
	}
	return b.encode(src, src.Frames())
}

func (b *muxBackend[U]) encode(block audio.Block, frames int) (int, error) {
	if err := b.enc.Encode(block, b.emit); err != nil {
		return 0, err
	}
	return frames, nil
}

// Finish drains the encoder and completes the file with the final stream.
func (b *muxBackend[U]) Finish() error {
	if err := b.enc.Flush(b.emit); err != nil {
		return err
	}
	if err := b.mux.Finish([]Stream{b.enc.Stream()}); err != nil {
		return err
	}
	b.finished = true
	return nil
}

// Release closes the encoder and, unless the file was finished, aborts the
// muxer.
func (b *muxBackend[U]) Release() error {
	if b.closed {
		return nil
	}
	b.closed = true
	var err error
	if !b.finished {
		err = b.mux.Abort()
	}
	return errors.Join(err, b.enc.Close())
}
