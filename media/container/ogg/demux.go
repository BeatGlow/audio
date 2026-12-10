package ogg

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	// maxHeaderBytes bounds the bytes a link may spend on its headers.
	maxHeaderBytes = 8 << 20
	bufferSize     = 64 << 10
)

// NewDemuxer implements media.DemuxContainer. Input with random access gets
// seeking and frame counts, and other input reads forward only.
//
// [media.Stream.Config] is the 34-byte STREAMINFO body for FLAC, the OpusHead
// packet for Opus with a time base of 48000, and the three header packets in
// Xiph lacing for Vorbis, as Matroska stores them.
//
// Packet times come from the granule positions of the pages. A page gives the
// end of the last packet that finishes on it, which becomes [media.Packet.End].
// The demuxer also gives [media.Packet.PTS] and [media.Packet.Duration] where
// the packets say how long they are. Times start at zero for the first sample
// the link decodes, so a stream that starts at a positive granule, as cropped
// and live streams do, still has PTS zero for its first packet. The granule of
// the last page ends the stream, and the demuxer spreads the excess over the
// last packets as [media.Packet.TrimEnd]. A Vorbis stream whose first page
// claims fewer samples than it holds starts that many samples late, which
// [media.Stream.PreSkip] records.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if o.TrackSelected {
		return nil, media.ErrTrackSelectionUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d := &demuxer{ctx: ctx, opts: o, in: in, random: in.RandomAccess(), limit: o.PacketLimit}
	src := in.Reader
	if d.random {
		src = io.NewSectionReader(in.At, 0, in.Size)
	}
	d.buf = bufio.NewReaderSize(src, bufferSize)
	d.chain = &countReader{r: d.buf}
	if err := d.openLink(nil); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("ogg: %w", err)
	}
	if d.random {
		return &seekDemuxer{d}, nil
	}
	return d, nil
}

// countReader counts the bytes taken from the buffered input, which is the
// input position of the next page.
type countReader struct {
	r *bufio.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// link is one chained logical stream.
type link struct {
	index  int // Stream index.
	tm     timer
	audio  int64 // Input offset of the first audio page, or -1 without an index.
	origin int64 // Granule of the first sample the link decodes.
	skip   int64 // Start the first page claims fewer samples than it holds.
	idx    *seekIndex
	meta   tag.Metadata
	name   string
}

type span struct{ off, n int }

type demuxer struct {
	ctx    context.Context
	opts   media.DemuxOptions
	in     media.Input
	random bool

	buf   *bufio.Reader
	chain *countReader

	streams []media.Stream
	links   []*link
	cur     *link
	rd      *pageReader

	// The queued page.
	arena   []byte
	q       []span
	offs    []int64
	durs    []int64
	trims   []int64
	qi      int
	pageEnd int64 // Granule at the page end, shifted to the link, or NoTime.
	eos     bool
	pos     int64 // PTS of the packet at q[qi].
	first   bool  // The next page is the first audio page of the link.
	resumed bool  // The next page follows a seek; its first packet has no known length.

	deferred    error // A read error held back until the queued packets are used.
	done        bool
	limit, read int
}

var (
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
	_ media.StreamLengther = (*seekDemuxer)(nil)
)

// Streams implements media.Demuxer. It grows as chained links open.
func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the tags of the link being read.
func (d *demuxer) Metadata() tag.Metadata { return d.cur.meta }

// TakeMetadataUpdates reports no in-band changes. A new link carries its tags
// in its stream.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

// Close implements media.Demuxer.
func (d *demuxer) Close() error { return nil }

// openLink reads the headers of the next link and its first audio page. For a
// link already known, which a seek back brings round again, it checks
// nothing more and adds no stream.
func (d *demuxer) openLink(known *link) error {
	lim := &io.LimitedReader{R: d.chain, N: maxHeaderBytes}
	rd := newPageReader(lim)
	var (
		headers [][]byte
		st      media.Stream
		res     media.Match
	)
	err := rd.SelectStream(func(first []byte) bool {
		h := bytes.Clone(first)
		s, m := media.Identify(Name, media.NativeStream{Headers: [][]byte{h}})
		if m == media.NoMatch {
			return false
		}
		headers, st, res = [][]byte{h}, s, m
		return true
	})
	if err != nil {
		if errors.Is(err, errNoMatchingStream) {
			if len(d.links) > 0 {
				return io.EOF // A later link with no supported stream ends the file.
			}
			return fmt.Errorf("%w: no supported stream", media.ErrUnsupported)
		}
		return err
	}
	// The selected stream gives its identification packet again.
	if _, err := rd.NextHeader(); err != nil {
		return err
	}
	for res == media.NeedMore {
		if len(headers) >= maxHeaders {
			return fmt.Errorf("%w: too many header packets", media.ErrUnsupported)
		}
		h, err := rd.NextHeader()
		if err != nil {
			return err
		}
		headers = append(headers, bytes.Clone(h))
		st, res = media.Identify(Name, media.NativeStream{Headers: headers})
	}
	if res != media.Matched {
		return fmt.Errorf("%w: invalid headers (%d packets, result %d)", media.ErrUnsupported, len(headers), res)
	}
	m, ok := mappingFor(st.Codec)
	if !ok {
		return fmt.Errorf("%w: no mapping for %q", media.ErrUnsupported, st.Codec)
	}
	switch d.opts.Metadata {
	case media.MetadataNone:
		st.Metadata = tag.Metadata{}
	case media.MetadataTextOnly:
		st.Metadata = tag.NewMetadata(st.Metadata.SourceTags(), nil)
	}

	// The tags belong to the link and reach the reader through Metadata,
	// which follows the link being read. Stream.Metadata stays empty, so the
	// reader does not merge the same tags twice.
	meta := st.Metadata
	st.Metadata = tag.Metadata{}
	l := known
	if l == nil {
		l = &link{index: len(d.links), tm: m.newTimer(st), audio: -1, meta: meta, name: st.NativeID}
		d.first = true
	} else {
		d.first = false
	}
	if l.tm != nil {
		l.tm.restart()
	}
	if d.random && rd.EndOfPage() && l.idx == nil {
		audio := d.chain.n
		sec := io.NewSectionReader(d.in.At, audio, d.in.Size-audio)
		l.idx, l.audio = newSeekIndex(sec, rd), audio
	}
	rd.SetSource(d.chain)
	d.rd, d.cur = rd, l
	d.q, d.qi, d.eos, d.pos, d.resumed = d.q[:0], 0, false, 0, false
	if err := d.fillPage(); err != nil {
		// A damaged first page is no reason to refuse the headers. Reading
		// reports it, as a stream cut off later does.
		d.deferred, d.q, d.qi = err, d.q[:0], 0
	}
	if known == nil {
		st.PreSkip += l.skip
		d.streams = append(d.streams, st)
		d.links = append(d.links, l)
	}
	return nil
}

// fillPage queues the packets that finish on the next page, with their times.
// The granule of the page is needed to time any of them, so the demuxer looks
// a page ahead.
func (d *demuxer) fillPage() error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	l := d.cur
	d.q, d.arena, d.qi = d.q[:0], d.arena[:0], 0
	d.offs, d.durs, d.trims = d.offs[:0], d.durs[:0], d.trims[:0]
	var (
		granule = int64(-1)
		eos     bool
	)
	for {
		p, err := d.rd.Next()
		if err != nil {
			return err
		}
		end := d.chain.n - int64(d.rd.Buffered())
		d.q = append(d.q, span{len(d.arena), len(p.Data)})
		d.offs = append(d.offs, max(end-int64(len(p.Data)), 0))
		d.arena = append(d.arena, p.Data...)
		if p.PageEnd {
			granule, eos = p.Granule, p.StreamEnd
			break
		}
	}
	d.eos = eos
	if eos && len(d.q) > 0 && d.q[len(d.q)-1].n == 0 {
		// Some muxers end a stream with an empty packet that carries no audio.
		d.q = d.q[:len(d.q)-1]
		d.offs = d.offs[:len(d.offs)-1]
	}

	timed := l.tm != nil
	var sum int64
	for _, s := range d.q {
		var n int64
		if timed {
			n, _ = l.tm.next(d.arena[s.off : s.off+s.n])
		}
		d.durs = append(d.durs, n)
		d.trims = append(d.trims, 0)
		sum += n
	}

	if d.resumed && timed && l.tm.carries() && len(d.q) > 0 && granule >= 0 {
		// After a seek the packet before the first one is unknown, so the
		// first packet's length is what is left of the page.
		rest := sum - d.durs[0]
		d.durs[0] = max(granule-l.origin-d.pos-rest, 0)
		sum = rest + d.durs[0]
	}
	d.resumed = false

	if d.first {
		d.first = false
		l.origin = 0
		if timed && granule >= 0 {
			l.origin = granule - sum
			if eos {
				l.origin = max(l.origin, 0)
			} else if l.origin < 0 {
				if l.tm.carries() {
					l.skip = -l.origin
				} else {
					l.origin = 0
				}
			}
		}
	}

	d.pageEnd = media.NoTime
	if granule >= 0 {
		d.pageEnd = granule - l.origin
	}
	if eos && timed && d.pageEnd != media.NoTime {
		// The last page says how much of the last packets counts.
		excess := d.pos + sum - d.pageEnd
		for i := len(d.q) - 1; i >= 0 && excess > 0; i-- {
			d.trims[i] = min(excess, d.durs[i])
			excess -= d.trims[i]
		}
	}
	return nil
}

// ReadPacket implements media.Demuxer.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, media.ErrPacketLimit
	}
	for d.qi >= len(d.q) {
		if d.done {
			return media.Packet{}, io.EOF
		}
		var err error
		if d.deferred != nil {
			err, d.deferred = d.deferred, nil
		} else if d.eos {
			err = d.nextLink()
		} else {
			err = d.fillPage()
		}
		if err != nil {
			d.done = true
			if err == io.EOF {
				return media.Packet{}, io.EOF
			}
			return media.Packet{}, fmt.Errorf("ogg: %w", err)
		}
	}
	d.read++
	i, s, l := d.qi, d.q[d.qi], d.cur
	p := media.Packet{
		Stream:   l.index,
		Data:     d.arena[s.off : s.off+s.n],
		PTS:      media.NoTime,
		Duration: media.NoTime,
		End:      media.NoTime,
		Sync:     true,
		Offset:   d.offs[i],
	}
	if l.tm != nil {
		p.PTS, p.Duration, p.TrimEnd = d.pos, d.durs[i], d.trims[i]
		d.pos += d.durs[i]
	}
	if i == len(d.q)-1 {
		p.End = d.pageEnd
	}
	d.qi++
	return p, nil
}

// nextLink opens the link after the one that ended. It returns io.EOF at the
// end of the input.
func (d *demuxer) nextLink() error {
	if _, err := d.buf.Peek(1); err != nil {
		return err
	}
	var known *link
	if next := d.cur.index + 1; next < len(d.links) {
		known = d.links[next]
	}
	return d.openLink(known)
}

// seekDemuxer adds seeking and frame counts to input with random access.
type seekDemuxer struct{ *demuxer }

func (d *demuxer) link(stream int) *link {
	if stream < 0 || stream >= len(d.links) {
		return nil
	}
	return d.links[stream]
}

// load builds the seek index of a link.
func (d *demuxer) load(l *link) error {
	if l.idx == nil || l.tm == nil {
		return media.ErrUnsupported
	}
	return l.idx.Load(d.ctx, func(*pageReader) (int64, error) { return l.origin, nil })
}

// StreamLength implements media.StreamLengther. It scans the pages of the link
// once.
func (s *seekDemuxer) StreamLength(stream int) (int64, bool) {
	l := s.link(stream)
	if l == nil || s.load(l) != nil {
		return 0, false
	}
	n := l.idx.EndGranule() - l.idx.StartGranule() - s.streams[stream].PreSkip
	return max(n, 0), true
}

// SeekPacket implements media.PacketSeeker. It lands on the last page that
// starts at or before pts and returns the time of the first packet that
// produces output. Where a packet's length depends on the one before it, as
// in Vorbis, that is the packet after the first one, which primes the
// decoder.
func (s *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	l := s.link(stream)
	if l == nil {
		return 0, fmt.Errorf("ogg: %w: no stream %d", media.ErrUnsupported, stream)
	}
	if err := s.load(l); err != nil {
		return 0, fmt.Errorf("ogg: %w", err)
	}
	pts = max(pts, 0)
	target := pts + l.origin
	for {
		if err := s.ctx.Err(); err != nil {
			return 0, err
		}
		r, at, offset := l.idx.Locate(target)
		start := l.audio + offset
		sec := io.NewSectionReader(s.in.At, start, s.in.Size-start)
		s.buf.Reset(sec)
		s.chain.n = start
		r.SetSource(s.chain)
		s.rd, s.cur = r, l
		l.tm.restart()
		s.q, s.qi, s.eos, s.done, s.first = s.q[:0], 0, false, false, false
		s.pos = at - l.origin
		primes := l.tm.carries() && at != l.origin
		s.resumed = primes
		if err := s.fillPage(); err != nil {
			return 0, fmt.Errorf("ogg: %w", err)
		}
		landed := s.pos
		if primes && len(s.durs) > 0 {
			landed += s.durs[0]
		}
		if at != l.origin && (landed > pts || primes && s.eos) {
			// The page cannot give a clean start: try the one before.
			target = at - 1
			continue
		}
		return landed, nil
	}
}
