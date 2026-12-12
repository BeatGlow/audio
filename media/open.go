package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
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
// probes when withSequencers is set, then the probes of containers that are
// DeepProbers, so an input another format recognizes costs no read far into
// it.
// minSignature is the length of the shortest signature among the formats.
const minSignature = 4

func (s snapshot) detect(ctx context.Context, at io.ReaderAt, size int64, withSequencers bool) (DemuxContainer, Sequencer, error) {
	// A probe that recognizes its signature but finds the header cut short
	// reports io.ErrUnexpectedEOF. Another format may still match, so the
	// first such error waits until nothing does.
	var truncated error
	probe := func(deep bool) (DemuxContainer, error) {
		for _, c := range s.containers {
			d, ok := c.(DemuxContainer)
			if !ok || isDeep(d) != deep {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			found, err := d.Probe(ctx, at, size)
			if errors.Is(err, io.ErrUnexpectedEOF) {
				if truncated == nil {
					truncated = fmt.Errorf("media: probe %s: %w", d.Name(), err)
				}
				continue
			}
			if err != nil {
				return nil, probeError(d.Name(), err)
			}
			if found {
				return d, nil
			}
		}
		return nil, nil
	}
	if d, err := probe(false); d != nil || err != nil {
		return d, nil, err
	}
	if withSequencers {
		for _, t := range s.sequencers {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			found, err := t.Probe(ctx, at, size)
			if err != nil {
				return nil, nil, probeError(t.Name(), err)
			}
			if found {
				return nil, t, nil
			}
		}
	}
	if d, err := probe(true); d != nil || err != nil {
		return d, nil, err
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

// probeError names the format whose probe failed. The read limit ends the
// probe of whichever format reads next, so it is reported as the limiter's
// own error, without a format name.
func probeError(name string, err error) error {
	if errors.Is(err, ErrReadLimit) {
		for e := err; e != nil; e = errors.Unwrap(e) {
			if errors.Unwrap(e) == ErrReadLimit {
				return e
			}
		}
		return ErrReadLimit
	}
	return fmt.Errorf("media: probe %s: %w", name, err)
}

func isDeep(d DemuxContainer) bool {
	p, ok := d.(DeepProber)
	return ok && p.ProbesDeep()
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

// budget counts the bytes read from the caller's input against a limit.
type budget struct {
	mu    sync.Mutex
	limit int64
	used  int64
}

func (b *budget) err() error {
	return fmt.Errorf("%w: %d bytes", ErrReadLimit, b.limit)
}

// reserve claims up to want bytes. It returns how many may be read, and an
// error when none may.
func (b *budget) reserve(want int) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= b.limit {
		return 0, b.err()
	}
	n := int(min(int64(want), b.limit-b.used))
	b.used += int64(n)
	return n, nil
}

// refund gives back bytes that were reserved but not read.
func (b *budget) refund(n int) {
	if n <= 0 {
		return
	}
	b.mu.Lock()
	b.used -= int64(n)
	b.mu.Unlock()
}

func (b *budget) remaining() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limit - b.used
}

// limitReader stops a forward-only input at the read limit.
type limitReader struct {
	b *budget
	r io.Reader
}

func (l limitReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	allowed, err := l.b.reserve(len(p))
	if err != nil {
		return 0, err
	}
	n, err := l.r.Read(p[:allowed])
	l.b.refund(allowed - n)
	return n, err
}

// limitReaderAt stops a random-access input at the read limit.
type limitReaderAt struct {
	b *budget
	r io.ReaderAt
}

func (l limitReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	allowed, err := l.b.reserve(len(p))
	if err != nil {
		return 0, err
	}
	n, err := l.r.ReadAt(p[:allowed], off)
	l.b.refund(allowed - n)
	if allowed < len(p) && n == allowed && (err == nil || errors.Is(err, io.EOF)) {
		return n, l.b.err()
	}
	return n, err
}

const (
	// cacheSpan is the least a cached read takes from the input at once. A
	// read that starts in the first probeWindow bytes takes the rest of that
	// window, because most containers probe the head of the input. Reads
	// longer than probeWindow pass through.
	cacheSpan = 16 << 10

	// cacheRanges is how many ranges the cache keeps.
	cacheRanges = 4
)

// cacheRange holds input bytes from start. A short range ends at the sticky
// error, which is io.EOF or the read limit.
type cacheRange struct {
	start int64
	data  []byte
	err   error
}

// cacheReaderAt serves the many small reads of a probe from a few larger
// reads, because on a network share every read is a round trip.
type cacheReaderAt struct {
	r   io.ReaderAt
	end int64 // Size of the input in the coordinates of r.

	mu     sync.Mutex
	ranges []cacheRange // Least recently used first.
}

func (c *cacheReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(p) > probeWindow || off < 0 {
		return c.r.ReadAt(p, off)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if n, ok, err := c.serve(p, off); ok {
		return n, err
	}
	if off >= c.end {
		return 0, io.EOF
	}
	span := int64(max(len(p), cacheSpan))
	if off < probeWindow {
		span = max(span, probeWindow-off)
	}
	buf := make([]byte, int(min(span, c.end-off)))
	n, err := c.r.ReadAt(buf, off)
	buf = buf[:n]
	switch {
	case n == len(buf) && (err == nil || errors.Is(err, io.EOF)):
		err = nil
		if off+int64(n) >= c.end {
			err = io.EOF
		}
	case errors.Is(err, io.EOF), errors.Is(err, ErrReadLimit):
	default:
		return copy(p, buf), err
	}
	c.ranges = append(c.ranges, cacheRange{start: off, data: buf, err: err})
	if len(c.ranges) > cacheRanges {
		c.ranges = slices.Delete(c.ranges, 0, 1)
	}
	n, _, err = c.serve(p, off)
	return n, err
}

// serve answers a read from a cached range, and marks the range used.
func (c *cacheReaderAt) serve(p []byte, off int64) (int, bool, error) {
	for i, r := range slices.Backward(c.ranges) {
		end := r.start + int64(len(r.data))
		if off < r.start || off > end {
			continue
		}
		switch {
		case off+int64(len(p)) <= end:
		case r.err != nil:
		default:
			continue
		}
		n := copy(p, r.data[off-r.start:])
		c.ranges = append(slices.Delete(c.ranges, i, i+1), r)
		if n < len(p) {
			return n, true, r.err
		}
		return n, true, nil
	}
	return 0, false, nil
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

	icy    *tagdata.ICYReader
	budget *budget // The read limit, when there is one.
}

// newInput wraps r. An ICY stream is forward-only because the framing is
// removed on the way in.
func newInput(ctx context.Context, r io.Reader, cfg readerConfig) *input {
	in := &input{ctx: ctx, match: r}
	if cfg.readLimit > 0 {
		in.budget = &budget{limit: cfg.readLimit}
	}
	if cfg.icyInterval > 0 {
		in.icy = tagdata.NewICYReader(ctx, in.limited(r), cfg.icyInterval)
		in.src = in.icy
		return in
	}
	if section, ok := seekableSection(ctx, r, in.budget, cfg.cacheReads); ok {
		in.random = true
		in.demux = Input{Reader: section, At: section, Size: section.Size()}
		return in
	}
	in.src = ctxReader{ctx, in.limited(r)}
	return in
}

// limited applies the read limit to a forward-only source.
func (in *input) limited(r io.Reader) io.Reader {
	if in.budget == nil {
		return r
	}
	return limitReader{in.budget, r}
}

// isRandomAccess reports whether r is read in place, as seekableSection does.
func isRandomAccess(ctx context.Context, r io.Reader, cfg readerConfig) bool {
	if cfg.icyInterval > 0 {
		return false
	}
	_, ok := seekableSection(ctx, r, nil, false)
	return ok
}

// seekableSection returns a view of r from its current position to its end.
// The read limit, when b is not nil, counts the bytes read from r, and cache
// serves small reads from larger ones.
func seekableSection(ctx context.Context, r io.Reader, b *budget, cache bool) (*io.SectionReader, bool) {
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
	if b != nil {
		at = limitReaderAt{b, at}
	}
	if cache {
		at = &cacheReaderAt{r: at, end: end}
	}
	return io.NewSectionReader(at, start, end-start), true
}

// prepare buffers the head of a forward-only input.
func (in *input) prepare() error {
	if in.random || in.prepared {
		return nil
	}
	want := int64(probeWindow)
	if in.budget != nil {
		want = min(want, in.budget.remaining())
	}
	buf := make([]byte, want)
	n, err := io.ReadFull(in.src, buf)
	switch {
	case err == nil, errors.Is(err, ErrReadLimit):
		// At the limit, the prefix is what was read and the next read
		// reports the limit.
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
		Metadata:      o.cfg.metadata,
		NoFullScan:    o.cfg.noFullScan,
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
