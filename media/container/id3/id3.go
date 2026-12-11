package id3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	tagid3 "github.com/BeatGlow/audio/tag/id3"
)

// Name is the registered container name.
const Name = "id3"

const (
	maxLeadingTags = 8
	maxStreamTags  = 16 << 20                        // Larger tags are skipped unread on forward-only input.
	maxStreamScan  = 1<<28 + 2*tagdata.ID3HeaderSize // The most tag bytes before the audio.
	lookahead      = 64 << 10                        // How much payload a forward-only input replays.
)

// Container reads leading ID3v2 tags and opens what follows.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() { media.RegisterContainer(Container{}) }

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container. A tag has no file extension.
func (Container) Extensions() []string { return nil }

func errorf(format string, args ...any) error { return fmt.Errorf("id3: "+format, args...) }

// Probe implements media.DemuxContainer. It accepts input that starts with
// "ID3" and, once the header is complete, a valid ID3v2 header. A shorter
// input is accepted so that opening it reports the truncation.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [tagdata.ID3HeaderSize]byte
	n := int(min(size, int64(len(head))))
	if n < len(tagdata.ID3Signature) {
		return false, nil
	}
	if got, err := r.ReadAt(head[:n], 0); got < n {
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		return false, nil
	}
	if string(head[:len(tagdata.ID3Signature)]) != tagdata.ID3Signature {
		return false, nil
	}
	if n < len(head) {
		return true, nil
	}
	_, ok := tagdata.ID3LeadingSize(head[:])
	return ok, nil
}

// NewDemuxer implements media.DemuxContainer.
func (c Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.TrackSelected {
		return nil, errorf("%w", media.ErrTrackSelectionUnsupported)
	}
	if o.Open == nil {
		return nil, errorf("%w: no way to open the audio after the tag", media.ErrUnsupported)
	}
	if in.RandomAccess() {
		return openRandom(ctx, in, o)
	}
	if in.Reader == nil {
		return nil, errorf("nil input")
	}
	return openForward(ctx, in, o)
}

// leading collects the tags in front of the audio.
type leading struct {
	mode  media.MetadataMode
	texts []tag.SourceTag
	art   []tag.Artwork
	found bool
}

func (l *leading) add(m tag.Metadata) {
	if l.mode == media.MetadataNone {
		return
	}
	l.texts = append(l.texts, m.SourceTags()...)
	if l.mode != media.MetadataTextOnly {
		l.art = append(l.art, m.Artwork()...)
	}
	l.found = true
}

func (l *leading) metadata() tag.Metadata {
	if !l.found {
		return tag.Metadata{}
	}
	return tag.NewMetadata(l.texts, l.art)
}

func openRandom(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	var l leading
	l.mode = o.Metadata
	var offset int64
	for count := 0; ; count++ {
		var sig [len(tagdata.ID3Signature)]byte
		n, err := in.At.ReadAt(sig[:], offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, errorf("%w", err)
		}
		if offset >= in.Size || string(sig[:n]) != tagdata.ID3Signature {
			break
		}
		if count == maxLeadingTags {
			return nil, errorf("%w: more than %d leading tags", media.ErrUnsupported, maxLeadingTags)
		}
		var head [tagdata.ID3HeaderSize]byte
		if n, err := in.At.ReadAt(head[:], offset); n < len(head) {
			return nil, errorf("%w", tagEOF(err))
		}
		size, ok := tagdata.ID3LeadingSize(head[:])
		if !ok {
			return nil, errorf("%w: invalid ID3v2 header", media.ErrUnsupported)
		}
		if size > in.Size-offset {
			return nil, errorf("%w", io.ErrUnexpectedEOF)
		}
		if o.Metadata != media.MetadataNone {
			section := io.NewSectionReader(in.At, offset, size)
			m, _, err := tagid3.Parse(ctx, section, size)
			if err != nil {
				if cancelled := ctx.Err(); cancelled != nil {
					return nil, cancelled
				}
				// Optional malformed tags do not prevent playback.
			} else {
				l.add(m)
			}
		}
		offset += size
	}
	payload := func(skip int64) media.Input {
		section := io.NewSectionReader(in.At, offset+skip, in.Size-offset-skip)
		return media.Input{Reader: section, At: section, Size: section.Size()}
	}
	inner, skip, err := openPayload(ctx, o, payload(0), func() (int64, bool) {
		pos, rate, err := mp3.ProbeAfterID3(payload(0).At, in.Size-offset, 0)
		return pos, err == nil && rate != 0 && pos > 0
	}, payload)
	if err != nil {
		return nil, err
	}
	return newDemuxer(inner, l.metadata(), offset+skip), nil
}

func openForward(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	var l leading
	l.mode = o.Metadata
	stream := &countReader{ctx: ctx, r: in.Reader}
	var buffered = newPeeker(stream)
	var offset int64
	for count := 0; ; count++ {
		prefix, err := buffered.peek(len(tagdata.ID3Signature))
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, errorf("%w", err)
		}
		if string(prefix) != tagdata.ID3Signature {
			break
		}
		if count == maxLeadingTags {
			return nil, errorf("%w: more than %d leading tags", media.ErrUnsupported, maxLeadingTags)
		}
		head, err := buffered.peek(tagdata.ID3HeaderSize)
		if err != nil {
			return nil, errorf("%w", tagEOF(err))
		}
		size, ok := tagdata.ID3LeadingSize(head)
		if !ok || size > maxStreamScan-offset {
			return nil, errorf("%w: invalid ID3v2 header", media.ErrUnsupported)
		}
		if o.Metadata == media.MetadataTextOnly {
			// Parse through the stream so artwork bytes are discarded as they
			// pass instead of being held in memory.
			src := &forwardAt{r: buffered, size: size}
			m, _, err := tagid3.Parse(ctx, src, size)
			if err != nil {
				if cancelled := ctx.Err(); cancelled != nil {
					return nil, cancelled
				}
			} else {
				l.add(m)
			}
			if _, err := io.CopyN(io.Discard, buffered, size-src.pos); err != nil {
				return nil, errorf("%w", tagEOF(err))
			}
		} else if size <= maxStreamTags-offset && o.Metadata != media.MetadataNone {
			data := make([]byte, size)
			if _, err := io.ReadFull(buffered, data); err != nil {
				return nil, errorf("%w", tagEOF(err))
			}
			m, _, err := tagid3.Parse(ctx, bytes.NewReader(data), size)
			if err != nil {
				if cancelled := ctx.Err(); cancelled != nil {
					return nil, cancelled
				}
			} else {
				l.add(m)
			}
		} else if _, err := io.CopyN(io.Discard, buffered, size); err != nil {
			return nil, errorf("%w", tagEOF(err))
		}
		offset += size
	}
	// Keep the start of the payload, in case it must be replayed after a
	// scan for the first audio frame.
	var captured replay
	payload := io.TeeReader(buffered, &captured)
	inner, err := o.Open(ctx, media.Input{Reader: payload, Size: -1})
	skip := int64(0)
	if err != nil {
		if !errors.Is(err, media.ErrUnsupported) || captured.overflow {
			return nil, errorf("%w", err)
		}
		prefix := bytes.NewReader(captured.data)
		pos, rate, scanErr := mp3.ProbeAfterID3(prefix, prefix.Size(), 0)
		if scanErr != nil || rate == 0 || pos <= 0 {
			return nil, err
		}
		skip = pos
		rest := io.MultiReader(bytes.NewReader(captured.data[pos:]), buffered)
		inner, err = o.Open(ctx, media.Input{Reader: rest, Size: -1})
		if err != nil {
			return nil, errorf("%w", err)
		}
	}
	return newDemuxer(inner, l.metadata(), offset+skip), nil
}

// openPayload opens the audio after the tags. If no container recognizes
// it, the first MP3 frame within the next 4 KiB, found by find, starts it.
func openPayload(ctx context.Context, o media.DemuxOptions, in media.Input,
	find func() (int64, bool), at func(skip int64) media.Input,
) (media.Demuxer, int64, error) {
	inner, err := o.Open(ctx, in)
	if err == nil {
		return inner, 0, nil
	}
	if !errors.Is(err, media.ErrUnsupported) {
		return nil, 0, errorf("%w", err)
	}
	pos, ok := find()
	if !ok {
		return nil, 0, errorf("%w", err)
	}
	inner, err = o.Open(ctx, at(pos))
	if err != nil {
		return nil, 0, errorf("%w", err)
	}
	return inner, pos, nil
}

func tagEOF(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// maxUnwrap bounds the chain of wrapping demuxers the container follows.
const maxUnwrap = 16

// demuxer yields the packets of the demuxer after the tags.
//
// The reader merges the file-level metadata of a wrapping chain outermost
// first, which would put the leading tags before the payload's own. To keep
// the payload first, the demuxer merges the whole chain itself and shows the
// reader a view of the inner demuxer that hides its metadata but keeps its
// other capabilities.
type demuxer struct {
	inner media.Demuxer
	view  media.Demuxer
	meta  tag.Metadata
	base  int64 // Bytes before the payload.
}

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.Unwrapper      = (*demuxer)(nil)
)

func newDemuxer(inner media.Demuxer, meta tag.Metadata, base int64) *demuxer {
	return &demuxer{inner: inner, view: hideMetadata(inner), meta: meta, base: base}
}

// Unwrap implements media.Unwrapper. The demuxer it returns streams and
// seeks like the inner one but reports no metadata, because Metadata of d
// already includes it.
func (d *demuxer) Unwrap() media.Demuxer { return d.view }

// Streams implements media.Demuxer.
func (d *demuxer) Streams() []media.Stream { return d.inner.Streams() }

// ReadPacket implements media.Demuxer. Offsets count from the start of the
// input.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	p, err := d.inner.ReadPacket()
	if err == nil && p.Offset >= 0 {
		p.Offset += d.base
	}
	return p, err
}

// Close implements media.Demuxer.
func (d *demuxer) Close() error { return d.inner.Close() }

// chain lists the metadata sources of the inner demuxer and what it wraps,
// outermost first.
func (d *demuxer) chain() []media.MetadataSource {
	var found []media.MetadataSource
	cur := d.inner
	for range maxUnwrap {
		if s, ok := cur.(media.MetadataSource); ok {
			found = append(found, s)
		}
		u, ok := cur.(media.Unwrapper)
		if !ok {
			break
		}
		if cur = u.Unwrap(); cur == nil {
			break
		}
	}
	return found
}

// Metadata implements media.MetadataSource. The payload's own file-level
// tags take precedence over the leading tags.
func (d *demuxer) Metadata() tag.Metadata {
	var merged tag.Metadata
	for _, s := range d.chain() {
		merged = tag.WithFallback(merged, s.Metadata())
	}
	return tag.WithFallback(merged, d.meta)
}

// TakeMetadataUpdates implements media.MetadataSource. Tags in front of the
// audio do not change, so these are the inner demuxers' updates.
func (d *demuxer) TakeMetadataUpdates() []tag.Update {
	var updates []tag.Update
	for _, s := range d.chain() {
		updates = append(updates, s.TakeMetadataUpdates()...)
	}
	return updates
}

// hidden shows a demuxer without its metadata.
type hidden struct{ media.Demuxer }

type hiddenSeeker struct {
	hidden
	media.PacketSeeker
}

type hiddenCounter struct {
	hidden
	media.StreamLengther
}

type hiddenBoth struct {
	hidden
	media.PacketSeeker
	media.StreamLengther
}

// hideMetadata returns a view of d that keeps its packet seeking and frame
// counting, found through any wrappers, and drops everything else.
func hideMetadata(d media.Demuxer) media.Demuxer {
	var seeker media.PacketSeeker
	var counter media.StreamLengther
	cur := d
	for range maxUnwrap {
		if s, ok := cur.(media.PacketSeeker); ok && seeker == nil {
			seeker = s
		}
		if c, ok := cur.(media.StreamLengther); ok && counter == nil {
			counter = c
		}
		u, ok := cur.(media.Unwrapper)
		if !ok {
			break
		}
		if cur = u.Unwrap(); cur == nil {
			break
		}
	}
	h := hidden{d}
	switch {
	case seeker != nil && counter != nil:
		return hiddenBoth{h, seeker, counter}
	case seeker != nil:
		return hiddenSeeker{h, seeker}
	case counter != nil:
		return hiddenCounter{h, counter}
	}
	return h
}

// peeker reads ahead without consuming, for forward-only input.
type peeker struct {
	r   io.Reader
	buf []byte
}

func newPeeker(r io.Reader) *peeker { return &peeker{r: r} }

func (p *peeker) peek(n int) ([]byte, error) {
	for len(p.buf) < n {
		var chunk [tagdata.ID3HeaderSize]byte
		m, err := p.r.Read(chunk[:n-len(p.buf)])
		p.buf = append(p.buf, chunk[:m]...)
		if err != nil {
			return slices.Clone(p.buf), err
		}
	}
	return slices.Clone(p.buf[:n]), nil
}

func (p *peeker) Read(b []byte) (int, error) {
	if len(p.buf) > 0 {
		n := copy(b, p.buf)
		p.buf = p.buf[n:]
		return n, nil
	}
	return p.r.Read(b)
}

// forwardWindow is how much of the most recent read a forwardAt keeps.
const forwardWindow = 4 << 10

// forwardAt presents one tag of a forward-only stream as an io.ReaderAt. A
// read ahead of the position discards the gap. A read behind it works only
// inside the last forwardWindow bytes. It never reads past size. Nothing may
// use it after the tag was parsed.
type forwardAt struct {
	r    io.Reader
	size int64
	pos  int64  // Tag bytes consumed.
	win  []byte // The last bytes read, ending at pos.
}

func (f *forwardAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errorf("negative offset")
	}
	if off >= f.size {
		return 0, io.EOF
	}
	var short bool
	if off+int64(len(p)) > f.size {
		p = p[:f.size-off]
		short = true
	}
	if off < f.pos {
		start := f.pos - int64(len(f.win))
		if off < start || off+int64(len(p)) > f.pos {
			return 0, errorf("read at %d behind the stream position %d", off, f.pos)
		}
		n := copy(p, f.win[off-start:])
		if short {
			return n, io.EOF
		}
		return n, nil
	}
	if gap := off - f.pos; gap > 0 {
		n, err := io.CopyN(io.Discard, f.r, gap)
		f.pos += n
		f.win = f.win[:0]
		if err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(f.r, p)
	f.pos += int64(n)
	f.win = append(f.win, p[:n]...)
	if extra := len(f.win) - forwardWindow; extra > 0 {
		f.win = f.win[:copy(f.win, f.win[extra:])]
	}
	if err == nil && short {
		err = io.EOF
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = io.EOF
	}
	return n, err
}

// countReader checks the context before each read.
type countReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *countReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// replay keeps the first bytes that pass through it.
type replay struct {
	data     []byte
	overflow bool
}

func (r *replay) Write(p []byte) (int, error) {
	if r.overflow {
		return len(p), nil
	}
	n := min(len(p), lookahead-len(r.data))
	r.data = append(r.data, p[:n]...)
	r.overflow = n < len(p)
	return len(p), nil
}
