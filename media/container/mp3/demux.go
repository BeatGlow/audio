package mp3

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"

	core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
)

// NewDemuxer implements media.DemuxContainer. A random-access input also
// supports packet seeking and, for a stream without a frame count, a frame
// count.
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
	d := &demuxer{ctx: ctx, limit: o.PacketLimit, tail: -1, noFull: o.NoFullScan}
	d.fr.ctx = ctx
	random := in.RandomAccess()
	if random {
		d.at, d.size = in.At, in.Size
		d.fr.point(io.NewSectionReader(in.At, 0, in.Size), 0)
	} else {
		d.fr.point(in.Reader, 0)
	}
	if err := d.start(); err != nil {
		if cancelled := ctx.Err(); cancelled != nil {
			return nil, cancelled
		}
		return nil, errorf("%w", err)
	}
	if random {
		return &seekDemuxer{d}, nil
	}
	return d, nil
}

type demuxer struct {
	ctx    context.Context
	fr     frameReader
	at     io.ReaderAt // Set for random-access input.
	size   int64
	stream media.Stream
	spf    int64 // Samples per frame.
	limit  int

	// The first audio frame is read ahead to learn the format, and waits in
	// pending. firstAt is its offset.
	pending   []byte
	pendingAt int64
	has       bool
	firstAt   int64

	tail int64 // Sample tick where the trailing padding starts, or -1.

	n        int64 // Audio frames delivered, which is the index of the next one.
	packets  int
	terminal error
	closed   bool

	index *index

	noFull bool // Do not scan the whole input for a length or a seek.
	info   core.Frame
	end    int64 // Offset where the audio ends, before any trailer.
	total  int64 // Ticks of all frames, or zero when the count is unknown.

	// Seek data from the tag frame, for approximate seeks.
	tagAt    int64
	tagBytes int64
	toc      [100]byte
	hasTOC   bool
}

var _ media.Demuxer = (*demuxer)(nil)

// start reads the tag frame, if any, and the first audio frame.
func (d *demuxer) start() error {
	frame, at, info, err := d.fr.next()
	if err != nil {
		return noFrames(err)
	}
	var (
		frames  uint32
		counted bool
		gapless bool
		delay   int
		padding int
	)
	if tag, ok := core.ParseXingTag(frame, info.SampleRate, info.Channels); ok {
		counted, frames = true, tag.Frames
		d.tagAt, d.tagBytes = at, int64(tag.Bytes)
		d.toc, d.hasTOC = tag.TOC, tag.HasTOC
		if frames != 0 && frames <= core.MaxFrames {
			delay, padding, gapless = core.ParseLAME(frame, tag.LAMEOffset)
		}
	} else if tag, ok := core.ParseVBRITag(frame); ok {
		counted, frames = true, tag.Frames
		d.tagAt, d.tagBytes = at, int64(tag.Bytes)
	} else {
		// Not a tag: the first frame is audio.
		d.hold(frame, at)
	}
	if counted {
		// A tag frame carries no audio. The format comes from the next frame.
		if frame, at, info, err = d.fr.next(); err != nil {
			return noFrames(err)
		}
		d.hold(frame, at)
	}
	d.spf, d.info = int64(info.Samples), info
	format := audio.Format{
		RateHz:   info.SampleRate,
		Layout:   audio.LayoutFromMask(info.Channels, 0),
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	stream, match := media.Identify(Name, media.NativeStream{ID: nativeID, Format: format})
	if match != media.Matched {
		return errorf("%w: no mapping for the frames", media.ErrUnsupported)
	}
	d.stream = stream
	d.firstAt = d.pendingAt
	if d.at != nil {
		d.end = audioEnd(d.at, d.size, d.firstAt)
	}
	if counted && frames != 0 && frames <= core.MaxFrames {
		// The frames in the tag are of this stream's size, so the count of
		// the first frame's header applies.
		samples := int64(frames) * d.spf
		if gapless {
			head := int64(delay + core.LAMEDecoderDelay)
			tail := int64(max(padding-core.LAMEDecoderDelay, 0))
			d.stream.PreSkip = head
			d.tail = samples - tail
			samples = max(samples-head-tail, 0)
		}
		d.stream.Frames = samples
		d.total = int64(frames) * d.spf
	} else if d.at != nil {
		d.estimate(info)
	}
	return nil
}

func noFrames(err error) error {
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: no audio frames", core.ErrCorruptStream)
	}
	return err
}

// hold keeps a copy of a frame for the first ReadPacket.
func (d *demuxer) hold(frame []byte, at int64) {
	d.pending = append(d.pending[:0], frame...)
	d.pendingAt, d.has = at, true
}

// Streams implements media.Demuxer.
func (d *demuxer) Streams() []media.Stream { return []media.Stream{d.stream} }

// Close implements media.Demuxer.
func (d *demuxer) Close() error {
	d.closed = true
	d.pending, d.index = nil, nil
	return nil
}

// ReadPacket implements media.Demuxer. A packet is one frame, which stays
// valid until the next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, errorf("%w", io.ErrClosedPipe)
	}
	if d.terminal != nil {
		return media.Packet{}, d.terminal
	}
	p, err := d.read()
	if err != nil {
		d.terminal = err
		return media.Packet{}, err
	}
	return p, nil
}

func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.packets >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	if d.n == core.MaxFrames {
		return media.Packet{}, errorf("%w", core.ErrFrameLimit)
	}
	var frame []byte
	var at int64
	if d.has {
		frame, at, d.has = d.pending, d.pendingAt, false
	} else {
		var err error
		if frame, at, _, err = d.fr.next(); err != nil {
			if errors.Is(err, io.EOF) {
				return media.Packet{}, io.EOF
			}
			return media.Packet{}, errorf("%w", err)
		}
	}
	pts := d.n * d.spf
	p := media.Packet{
		Data:     frame,
		PTS:      pts,
		Duration: d.spf,
		End:      media.NoTime,
		Sync:     true,
		Offset:   at,
	}
	if d.tail >= 0 {
		p.TrimEnd = max(0, min(d.spf, pts+d.spf-d.tail))
	}
	d.n++
	d.packets++
	return p, nil
}

// seekDemuxer adds exact seeks and frame counts to a random-access input.
type seekDemuxer struct{ *demuxer }

var (
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
	_ media.StreamLengther = (*seekDemuxer)(nil)
)

// SeekPacket implements media.PacketSeeker. It lands on the frame that holds
// sample pts, or on the last frame when pts is beyond the stream.
func (d *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if d.closed {
		return 0, errorf("%w", io.ErrClosedPipe)
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if stream != 0 || pts < 0 {
		return 0, errorf("%w: invalid seek to %d in stream %d", media.ErrUnsupported, pts, stream)
	}
	if d.noFull && d.index == nil {
		return d.seekNear(pts)
	}
	idx, err := d.buildIndex()
	if err != nil {
		return 0, err
	}
	if len(idx.offsets) == 0 {
		return 0, errorf("%w: no frames to seek to", core.ErrCorruptStream)
	}
	i := min(pts/d.spf, int64(len(idx.offsets)-1))
	off := idx.offsets[i]
	d.fr.point(io.NewSectionReader(d.at, off, d.size-off), off)
	d.has, d.terminal, d.n = false, nil, i
	return i * d.spf, nil
}

// StreamLength implements media.StreamLengther. It reports the length of a stream
// whose tag has none, from the index of the whole file. A file that ends in
// damage has no known length.
func (d *seekDemuxer) StreamLength(stream int) (int64, bool) {
	if stream != 0 || d.closed {
		return 0, false
	}
	if d.stream.Frames >= 0 && !d.stream.FramesEstimated {
		return d.stream.Frames, true
	}
	if d.index != nil && d.index.complete {
		return int64(len(d.index.offsets)) * d.spf, true
	}
	if d.noFull {
		return d.stream.Frames, d.stream.Frames >= 0
	}
	idx, err := d.buildIndex()
	if err != nil || !idx.complete {
		return 0, false
	}
	return int64(len(idx.offsets)) * d.spf, true
}

// index lists the offsets of the audio frames.
type index struct {
	offsets  []int64
	complete bool // The scan reached the clean end of the input.
}

// buildIndex scans the frame headers of the whole file once.
func (d *seekDemuxer) buildIndex() (*index, error) {
	if d.index != nil {
		return d.index, nil
	}
	scan := frameReader{ctx: d.ctx, free: d.fr.free, synced: true}
	scan.point(io.NewSectionReader(d.at, d.firstAt, d.size-d.firstAt), d.firstAt)
	idx := &index{}
	for len(idx.offsets) < core.MaxFrames {
		_, at, _, err := scan.next()
		if err != nil {
			if cancelled := d.ctx.Err(); cancelled != nil {
				return nil, cancelled
			}
			idx.complete = errors.Is(err, io.EOF)
			break
		}
		idx.offsets = append(idx.offsets, at)
	}
	d.index = idx
	return idx, nil
}
