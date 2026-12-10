package dts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sort"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// maxLeading bounds the units dropped before the first one a decoder can
// start from.
const maxLeading = 1 << 12

// NewDemuxer implements media.DemuxContainer. It reads the file chunks of a
// DTS-HD file, finds the first unit a decoder can start from, and builds
// the stream from it.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.TrackSelected {
		return nil, errorf("%w", media.ErrTrackSelectionUnsupported)
	}
	if in.Reader == nil {
		return nil, errorf("nil input")
	}
	size := int64(-1)
	if in.RandomAccess() {
		size = in.Size
	}
	d := &demuxer{ctx: ctx, in: in, limit: o.PacketLimit}
	d.src = newSource(in.Reader, 0, -1)
	head, err := d.src.peek(len(hdMagic))
	if err != nil {
		return nil, errorf("%w", err)
	}
	var hd hdHeader
	d.end = size
	if string(head) == hdMagic {
		hd, err = readChunks(d.src, size)
		if err != nil {
			return nil, err
		}
		d.start, d.end = hd.start, hd.end
		d.src.truncate(hd.end)
	}
	d.pos = d.src.pos()
	first, err := d.readFirst()
	if err != nil {
		return nil, err
	}
	stream, match := media.Identify(Name, media.NativeStream{
		ID:      nativeID,
		Headers: [][]byte{bytes.Clone(first.Data)},
	})
	if match != media.Matched {
		// Report why the decoder cannot take the stream.
		_, err := accessUnitFormat(first.Data)
		if err == nil {
			err = media.ErrUnsupported
		}
		return nil, errorf("%w", err)
	}
	if hd.audio && hd.samples > 0 && hd.rate == stream.Format.RateHz {
		stream.Frames = hd.samples
		stream.PreSkip = min(hd.padding, hd.duration)
		d.total = hd.duration
		d.totalKnown = true
	}
	// The first unit lasted what the decoder's rate says.
	first.Duration = d.unitTicks(first.Duration)
	d.streams = []media.Stream{stream}
	d.queued = &first
	d.pts = first.Duration
	return d, nil
}

type demuxer struct {
	ctx     context.Context
	in      media.Input
	src     *source
	streams []media.Stream
	limit   int

	start, end int64 // The stream's extent in the input. end is -1 when unknown.
	packets    int
	pts, pos   int64
	pending    int // Bytes of the last packet, consumed at the next read.
	queued     *media.Packet
	terminal   error
	closed     bool

	// The index of Sync units, built on first use from random-access input.
	indexed    bool
	index      []indexEntry
	total      int64
	totalKnown bool
}

type indexEntry struct{ offset, pts int64 }

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.StreamLengther = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

func (d *demuxer) Metadata() tag.Metadata { return tag.Metadata{} }

func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// unitTicks is the duration of a unit in ticks. Ticks are samples at the
// decoded rate, which is what the headers declare.
func (d *demuxer) unitTicks(samples int64) int64 { return samples }

// readFirst drops units until one a decoder can start from, and returns
// it as a packet at time zero.
func (d *demuxer) readFirst() (media.Packet, error) {
	for range maxLeading {
		p, err := d.read()
		if err != nil {
			if err == io.EOF {
				err = errorf("%w: no unit a decoder can start from", io.ErrUnexpectedEOF)
			}
			return media.Packet{}, err
		}
		if p.Sync {
			p.PTS = 0
			d.pts = 0
			d.packets = 1
			return p, nil
		}
		d.pts = 0
	}
	return media.Packet{}, errorf("%w: no unit a decoder can start from", media.ErrUnsupported)
}

// ReadPacket returns the next access unit. Its data is borrowed until the
// next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return media.Packet{}, d.terminal
	}
	if p := d.queued; p != nil {
		d.queued = nil
		return *p, nil
	}
	p, err := d.read()
	if err != nil {
		d.terminal = err
		return media.Packet{}, err
	}
	return p, nil
}

// frame reads the next unit from src and returns it with its headers. The
// unit stays in the window until the next call. It returns io.EOF at the
// end of the stream.
func nextUnit(src *source, done int) ([]byte, dts.Unit, error) {
	if err := src.skip(int64(done)); err != nil {
		return nil, dts.Unit{}, err
	}
	need := 10
	for {
		b, err := src.peek(need)
		if err != nil {
			return nil, dts.Unit{}, err
		}
		atEOF := len(b) < need
		if len(b) == 0 {
			return nil, dts.Unit{}, io.EOF
		}
		size, more, err := dts.UnitSize(b, atEOF)
		if err != nil {
			if errors.Is(err, dts.ErrInvalid) && zeroTail(src) {
				return nil, dts.Unit{}, io.EOF
			}
			return nil, dts.Unit{}, err
		}
		if size == 0 {
			if more <= len(b) {
				return nil, dts.Unit{}, io.ErrUnexpectedEOF
			}
			need = more
			continue
		}
		b, err = src.peek(size)
		if err != nil {
			return nil, dts.Unit{}, err
		}
		if len(b) < size {
			return nil, dts.Unit{}, io.ErrUnexpectedEOF
		}
		u, err := dts.ScanUnit(b)
		return b, u, err
	}
}

// zeroTail reports whether the rest of the input is a short run of zeros,
// as padding after the last unit.
func zeroTail(src *source) bool {
	const most = 4096
	b, err := src.peek(most)
	if err != nil || len(b) >= most {
		return false
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.packets >= d.limit {
		if b, _ := d.src.peek(1); len(b) == 0 {
			return media.Packet{}, io.EOF
		}
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	d.pos += int64(d.pending)
	data, u, err := nextUnit(d.src, d.pending)
	d.pending = 0
	if err != nil {
		if err == io.EOF {
			return media.Packet{}, io.EOF
		}
		if ctxErr := d.ctx.Err(); ctxErr != nil {
			return media.Packet{}, ctxErr
		}
		return media.Packet{}, errorf("%w", err)
	}
	d.pending = len(data)
	p := media.Packet{
		Data:     data,
		PTS:      d.pts,
		Duration: int64(u.Samples),
		End:      media.NoTime,
		Sync:     u.Sync,
		Offset:   d.pos,
	}
	d.pts += p.Duration
	d.packets++
	return p, nil
}

// scan reads the stream once, from random-access input, and records the
// Sync units. It stops at the first damaged unit and then reports the
// length as unknown.
func (d *demuxer) scan() {
	if d.indexed {
		return
	}
	d.indexed = true
	if !d.in.RandomAccess() {
		return
	}
	end := d.end
	if end < 0 || end > d.in.Size {
		end = d.in.Size
	}
	src := newSource(io.NewSectionReader(d.in.At, d.start, end-d.start), d.start, -1)
	var pts, off int64
	done, first := 0, true
	known := false
	for {
		if d.ctx.Err() != nil {
			return
		}
		data, u, err := nextUnit(src, done)
		if err != nil {
			known = err == io.EOF
			break
		}
		if first {
			// Units before the first Sync one are not part of the stream.
			if !u.Sync {
				off += int64(len(data))
				done = len(data)
				continue
			}
			first = false
		}
		if u.Sync {
			d.index = append(d.index, indexEntry{offset: d.start + off, pts: pts})
		}
		pts += int64(u.Samples)
		off += int64(len(data))
		done = len(data)
	}
	if known && !d.totalKnown {
		d.total, d.totalKnown = pts, true
	}
	if !known {
		d.totalKnown = false
	}
}

// StreamLength implements media.StreamLengther. A DTS-HD file with an AUPR-HDR
// chunk gives its length. For other input it is found by scanning the
// stream once, which needs random access.
func (d *demuxer) StreamLength(stream int) (int64, bool) {
	if stream != 0 {
		return 0, false
	}
	if !d.totalKnown {
		d.scan()
	}
	return d.total, d.totalKnown
}

// SeekPacket implements media.PacketSeeker. It lands on the last Sync unit
// at or before pts. A target at or after the end lands at the end, where the
// next ReadPacket returns io.EOF. It needs random access.
func (d *demuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if stream != 0 {
		return 0, errorf("no stream %d", stream)
	}
	if pts < 0 {
		return 0, errorf("invalid seek time %d", pts)
	}
	if !d.in.RandomAccess() {
		return 0, errorf("%w", media.ErrSeekRequired)
	}
	d.scan()
	if len(d.index) == 0 {
		return 0, errorf("%w: the stream has no unit to seek to", media.ErrUnsupported)
	}
	i := sort.Search(len(d.index), func(i int) bool { return d.index[i].pts > pts }) - 1
	i = max(i, 0)
	e := d.index[i]
	end := d.end
	if end < 0 || end > d.in.Size {
		end = d.in.Size
	}
	d.src = newSource(io.NewSectionReader(d.in.At, e.offset, end-e.offset), e.offset, -1)
	d.pending, d.queued, d.terminal = 0, nil, nil
	d.pos, d.pts = e.offset, e.pts
	return e.pts, nil
}
