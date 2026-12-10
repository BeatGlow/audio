package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	// probeWindow is how much of a forward-only input the reader buffers so
	// containers can probe it. Random-access inputs are probed in place.
	probeWindow = 64 << 10

	// maxNesting is the deepest chain of nested containers, such as stacked
	// leading tags in front of audio.
	maxNesting = 4

	// maxUnwrap bounds the chain of wrapping demuxers the reader follows.
	maxUnwrap = 16
)

// snapshot is the registry as it stood when an open began. The reader uses
// it for the whole open, including nested containers and codec lookups.
type snapshot struct {
	containers []Container
	codecs     []Codec
	sequencers []Sequencer
}

func takeSnapshot() snapshot {
	return snapshot{Containers(), Codecs(), Sequencers()}
}

func (s snapshot) decodeCodec(id CodecID) (DecodeCodec, bool) {
	if id == "" {
		return nil, false
	}
	for _, c := range s.codecs {
		if c.ID() == id {
			d, ok := c.(DecodeCodec)
			return d, ok
		}
	}
	return nil, false
}

// detect runs the container probes in registration order, then the sequencer
// probes when withSequencers is set.
// minSignature is the length of the shortest signature among the formats.
const minSignature = 4

func (s snapshot) detect(ctx context.Context, at io.ReaderAt, size int64, withSequencers bool) (DemuxContainer, Sequencer, error) {
	// A probe that recognizes its signature but finds the header cut short
	// reports io.ErrUnexpectedEOF. Another format may still match, so the
	// first such error waits until nothing does.
	var truncated error
	for _, c := range s.containers {
		d, ok := c.(DemuxContainer)
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		found, err := d.Probe(ctx, at, size)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			if truncated == nil {
				truncated = fmt.Errorf("media: probe %s: %w", d.Name(), err)
			}
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("media: probe %s: %w", d.Name(), err)
		}
		if found {
			return d, nil, nil
		}
	}
	if withSequencers {
		for _, t := range s.sequencers {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			found, err := t.Probe(ctx, at, size)
			if err != nil {
				return nil, nil, fmt.Errorf("media: probe %s: %w", t.Name(), err)
			}
			if found {
				return nil, t, nil
			}
		}
	}
	if truncated != nil {
		return nil, nil, truncated
	}
	if size > 0 && size < minSignature {
		// Too short to hold the signature of any format.
		return nil, nil, fmt.Errorf("media: input of %d bytes: %w", size, io.ErrUnexpectedEOF)
	}
	return nil, nil, ErrUnsupported
}

// ctxReader checks the context before each read.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// ctxReaderAt checks the context before each read.
type ctxReaderAt struct {
	ctx context.Context
	r   io.ReaderAt
}

func (c ctxReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.ReadAt(p, off)
}

// seekReaderAt gives random reads to a seekable input without ReadAt. The
// reader owns the input's position from then on.
type seekReaderAt struct {
	ctx context.Context
	mu  sync.Mutex
	rs  io.ReadSeeker
}

func (s *seekReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.rs.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(s.rs, p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = io.EOF
	}
	return n, err
}

// input is the reader's view of the caller's io.Reader.
type input struct {
	ctx   context.Context
	match io.Reader // The caller's handle, for input containers.

	// Random access: demux is a section reader, which keeps io.Seeker and
	// io.ReaderAt, and probes run in place.
	random bool
	demux  Input

	// Forward-only: the first bytes are buffered for probing.
	src      io.Reader
	prefix   []byte
	rest     io.Reader
	prepared bool

	icy *tagdata.ICYReader
}

// newInput wraps r. An ICY stream is forward-only because the framing is
// removed on the way in.
func newInput(ctx context.Context, r io.Reader, cfg readerConfig) *input {
	in := &input{ctx: ctx, match: r}
	if cfg.icyInterval > 0 {
		in.icy = tagdata.NewICYReader(ctx, r, cfg.icyInterval)
		in.src = in.icy
		return in
	}
	if section, ok := seekableSection(ctx, r); ok {
		in.random = true
		in.demux = Input{Reader: section, At: section, Size: section.Size()}
		return in
	}
	in.src = ctxReader{ctx, r}
	return in
}

// seekableSection returns a view of r from its current position to its end.
func seekableSection(ctx context.Context, r io.Reader) (*io.SectionReader, bool) {
	seeker, ok := r.(io.Seeker)
	if !ok {
		return nil, false
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, false
	}
	end, err := seeker.Seek(0, io.SeekEnd)
	if _, restore := seeker.Seek(start, io.SeekStart); err != nil || restore != nil || end < start {
		return nil, false
	}
	var at io.ReaderAt
	switch x := r.(type) {
	case io.ReaderAt:
		at = ctxReaderAt{ctx, x}
	case io.ReadSeeker:
		at = &seekReaderAt{ctx: ctx, rs: x}
	default:
		return nil, false
	}
	return io.NewSectionReader(at, start, end-start), true
}

// prepare buffers the head of a forward-only input.
func (in *input) prepare() error {
	if in.random || in.prepared {
		return nil
	}
	buf := make([]byte, probeWindow)
	n, err := io.ReadFull(in.src, buf)
	switch {
	case err == nil:
		in.rest = in.src
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		in.rest = bytes.NewReader(nil)
	default:
		return err
	}
	in.prefix, in.prepared = buf[:n], true
	return nil
}

// probeAt returns the random-access view containers probe. For a
// forward-only input this is the buffered head, and size is its length.
func (in *input) probeAt() (io.ReaderAt, int64, error) {
	if in.random {
		return in.demux.At, in.demux.Size, nil
	}
	if err := in.prepare(); err != nil {
		return nil, 0, err
	}
	return bytes.NewReader(in.prefix), int64(len(in.prefix)), nil
}

// demuxInput is what a demuxer reads, from the start of the input.
func (in *input) demuxInput() Input {
	if in.random {
		return in.demux
	}
	if !in.prepared {
		return Input{Reader: in.src, Size: -1}
	}
	return Input{Reader: io.MultiReader(bytes.NewReader(in.prefix), in.rest), Size: -1}
}

// opened is the result of identifying an input.
type opened struct {
	snap      snapshot
	in        *input
	name      string
	demux     Demuxer
	sequencer Sequencer    // Set instead of demux for a tracker module.
	trackR    io.Reader    // The module's bytes, from the start.
	lead      tag.Metadata // Tags that lead a module, such as ID3.
	load      LoadOptions  // Options for the sequencer's Load.
}

// loadOptions returns the sequencer options of the reader configuration.
func (c readerConfig) loadOptions() LoadOptions {
	return LoadOptions{Track: c.track, TrackSelected: c.trackSelected}
}

func (o *opened) close() error {
	if o.demux != nil {
		return o.demux.Close()
	}
	return nil
}

// open identifies r and opens its demuxer, or selects its sequencer.
func open(ctx context.Context, r io.Reader, cfg readerConfig) (*opened, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snap := takeSnapshot()
	in := newInput(ctx, r, cfg)
	op := &opener{snap: snap, cfg: cfg}
	op.name, op.openFile = siblings(r, cfg)
	for _, c := range snap.containers {
		ic, ok := c.(InputContainer)
		if !ok || !ic.MatchInput(in.match) {
			continue
		}
		// An input container sees the caller's handle itself, such as an
		// optical drive, and keeps the random access of the input.
		din := in.demuxInput()
		din.Reader = in.match
		d, err := ic.NewDemuxer(ctx, din, op.options(0))
		if err != nil {
			return nil, err
		}
		return &opened{snap: snap, in: in, name: op.innermost(ic.Name()), demux: d}, nil
	}
	at, size, err := in.probeAt()
	if err != nil {
		return nil, err
	}
	if cfg.describe && size < 2 {
		// Probe has nothing to describe in an input that is too short to
		// hold a signature.
		return nil, fmt.Errorf("media: input of %d bytes: %w", size, io.EOF)
	}
	container, sequencer, err := snap.detect(ctx, at, size, true)
	if err != nil {
		return nil, err
	}
	if sequencer != nil {
		return &opened{snap: snap, in: in, name: sequencer.Name(), sequencer: sequencer, trackR: in.demuxInput().Reader,
			load: cfg.loadOptions()}, nil
	}
	d, err := container.NewDemuxer(ctx, in.demuxInput(), op.options(0))
	if err == nil {
		if td := op.module; td != nil {
			return &opened{snap: snap, in: in, name: td.sequencer.Name(), demux: d, sequencer: td.sequencer,
				trackR: td.input.Reader, lead: fileMetadata(d), load: cfg.loadOptions()}, nil
		}
	}
	if err != nil && cfg.describe && errors.Is(err, ErrSeekRequired) {
		if fd, ok := container.(ForwardDescriber); ok {
			if described, derr := fd.DescribeForward(ctx, in.demuxInput(), op.options(0)); derr == nil {
				d, err = described, nil
			}
		} else if in.prepared {
			// Describe the stream from the head of the input, as far as it
			// reaches.
			head := bytes.NewReader(in.prefix)
			view := Input{Reader: head, At: head, Size: int64(len(in.prefix))}
			if headed, derr := container.NewDemuxer(ctx, view, op.options(0)); derr == nil {
				d, err = describedOnly{headed}, nil
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return &opened{snap: snap, in: in, name: op.innermost(container.Name()), demux: d}, nil
}

// opener opens demuxers for one open, including nested ones, from one
// registry snapshot.
type opener struct {
	snap snapshot
	cfg  readerConfig

	// inner names the deepest container opened so far, at innerDepth, so
	// a file is named for the container that holds its audio, such as mp3
	// rather than the id3 tag around it.
	inner      string
	innerDepth int
	module     *sequencerDemuxer // The tracker module a nested open found.

	// name and openFile reach the files next to the input.
	name     string
	openFile func(name string) (io.ReadSeeker, error)
}

// siblings finds the name of the input and how to open the files beside it.
// An input that is a file, an *os.File or a type that wraps one and has its
// Name method, opens siblings in its own directory, through an os.Root so a
// name cannot leave it. The name must be the path of a regular file, which
// leaves out standard input and network handles.
func siblings(r io.Reader, cfg readerConfig) (string, func(string) (io.ReadSeeker, error)) {
	name, open := cfg.inputName, cfg.openFile
	named, ok := r.(interface{ Name() string })
	if !ok || named.Name() == "" {
		return name, open
	}
	if info, err := os.Stat(named.Name()); err != nil || !info.Mode().IsRegular() {
		return name, open
	}
	if name == "" {
		name = filepath.Base(named.Name())
	}
	if open == nil {
		dir := filepath.Dir(named.Name())
		open = func(name string) (io.ReadSeeker, error) {
			root, err := os.OpenRoot(dir)
			if err != nil {
				return nil, err
			}
			defer func() { _ = root.Close() }()
			f, err := root.Open(name)
			if err != nil {
				return nil, err
			}
			return f, nil
		}
	}
	return name, open
}

// innermost returns the deepest container name, or outer when nothing was
// nested.
func (o *opener) innermost(outer string) string {
	if o.inner != "" {
		return o.inner
	}
	return outer
}

func (o *opener) options(depth int) DemuxOptions {
	return DemuxOptions{
		Track:         o.cfg.track,
		TrackSelected: o.cfg.trackSelected,
		PacketLimit:   o.cfg.packetLimit,
		Metadata:      MetadataAll,
		OpenFile:      o.openFile,
		Name:          o.name,
		Open: func(ctx context.Context, in Input) (Demuxer, error) {
			return o.nested(ctx, in, depth+1)
		},
	}
}

// nested opens the input a container found inside its own, such as the audio
// after a leading tag. Input containers do not apply. A tracker module stands
// in as a sequencerDemuxer that open turns into a module reader.
func (o *opener) nested(ctx context.Context, in Input, depth int) (Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if depth > maxNesting {
		return nil, fmt.Errorf("%w: more than %d levels", ErrNesting, maxNesting)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wrapped := &input{ctx: ctx}
	if in.RandomAccess() {
		wrapped.random, wrapped.demux = true, in
	} else {
		wrapped.src = in.Reader
	}
	at, size, err := wrapped.probeAt()
	if err != nil {
		return nil, err
	}
	container, sequencer, err := o.snap.detect(ctx, at, size, true)
	if err != nil {
		return nil, err
	}
	if sequencer != nil {
		// A module behind a leading tag. The opener renders it.
		td := &sequencerDemuxer{sequencer: sequencer, input: wrapped.demuxInput()}
		o.module = td
		return td, nil
	}
	d, err := container.NewDemuxer(ctx, wrapped.demuxInput(), o.options(depth))
	if err != nil {
		return nil, err
	}
	if depth > o.innerDepth {
		o.inner, o.innerDepth = container.Name(), depth
	}
	return d, nil
}

// capability finds an optional capability on d or on a demuxer it wraps.
func capability[I any](d Demuxer) (I, bool) {
	for range maxUnwrap {
		if v, ok := d.(I); ok {
			return v, true
		}
		u, ok := d.(Unwrapper)
		if !ok {
			break
		}
		if d = u.Unwrap(); d == nil {
			break
		}
	}
	var none I
	return none, false
}

// capabilities lists every demuxer in a wrapping chain that has the
// capability, outermost first.
func capabilities[I any](d Demuxer) []I {
	var found []I
	for range maxUnwrap {
		if v, ok := d.(I); ok {
			found = append(found, v)
		}
		u, ok := d.(Unwrapper)
		if !ok {
			break
		}
		if d = u.Unwrap(); d == nil {
			break
		}
	}
	return found
}

// sequencerDemuxer stands for a tracker module found inside another input. It
// has no packets: open replaces it by the module's reader.
type sequencerDemuxer struct {
	sequencer Sequencer
	input     Input
}

func (*sequencerDemuxer) Streams() []Stream { return nil }
func (*sequencerDemuxer) ReadPacket() (Packet, error) {
	return Packet{}, fmt.Errorf("%w: a tracker module has no packets", ErrUnsupported)
}
func (*sequencerDemuxer) Close() error { return nil }

// describedOnly reports the streams that a demuxer found in the head of a
// forward-only input. It cannot read packets.
type describedOnly struct{ head Demuxer }

func (d describedOnly) Streams() []Stream { return d.head.Streams() }
func (describedOnly) ReadPacket() (Packet, error) {
	return Packet{}, fmt.Errorf("%w: the input is forward-only", ErrSeekRequired)
}
func (d describedOnly) Close() error { return d.head.Close() }
