package wave

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	headerBufferSize = 4 << 10
	packetBytes      = 32 << 10 // The size of the bulk reads, as before.
	probeLimit       = 64 << 10
	slack            = 8 // Spare capacity after each packet, for codecs that load whole words.
)

// Probe implements media.DemuxContainer. It accepts a RIFF, RF64 or BW64
// WAVE file whose header parses, including one whose encoding is not
// supported, so that opening it reports why.
func (Container) Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [12]byte
	if size < int64(len(head)) {
		if media.CutShort(r, size, "RIFF", "RF64", "BW64") {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return false, nil
	}
	if !sniff(head[:]) {
		return false, nil
	}
	window := min(size, probeLimit)
	br := bufio.NewReaderSize(io.NewSectionReader(r, 0, window), headerBufferSize)
	_, _, err := readStreamHeader(br, nil)
	switch {
	case err == nil, errors.Is(err, errUnsupported):
		return true, nil
	case window < size && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errMetadataLimit)):
		return true, nil // The header outgrows the probe window.
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return false, io.ErrUnexpectedEOF // The input ends inside the header.
	case errors.Is(err, media.ErrNoAudio):
		return false, err
	}
	return false, nil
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
	if in.Reader == nil {
		return nil, errorf("nil input")
	}
	counter := &countingReader{r: in.Reader}
	br := bufio.NewReaderSize(counter, headerBufferSize)
	random := in.RandomAccess()
	var tags tagdata.Result
	var tagTarget *tagdata.Result
	if o.Metadata != media.MetadataNone && !random {
		tagTarget = &tags
	}
	f, dataBytes, err := readStreamHeader(br, tagTarget)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		if errors.Is(err, errUnsupported) {
			return nil, errorf("%w: %w", media.ErrUnsupported, err)
		}
		return nil, errorf("%w", err)
	}
	if dataBytes >= 0 && dataBytes%int64(f.FrameSize) != 0 {
		return nil, errorf("%w", io.ErrUnexpectedEOF)
	}
	if random && o.Metadata != media.MetadataNone {
		// Optional malformed tags do not prevent playback. The scan also
		// finds tags after the audio.
		tags, _ = readTags(tagdata.WithReadContext(ctx, in.At), in.Size)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if o.Metadata == media.MetadataTextOnly {
		tags.Pictures = nil
	}

	stream, err := identify(f)
	if err != nil {
		return nil, err
	}
	stream.Sampler = f.Sampler
	if stream.Sampler == nil && random {
		stream.Sampler = findSmpl(tagdata.WithReadContext(ctx, in.At), in.Size)
	}
	d := &demuxer{
		ctx:       ctx,
		stream:    stream,
		frameSize: int64(f.FrameSize),
		dataBytes: dataBytes,
		remaining: dataBytes,
		limit:     o.PacketLimit,
		meta:      tags.Metadata(),
		r:         br,
	}
	if dataBytes >= 0 {
		d.stream.Frames = dataBytes / d.frameSize
	}
	d.packetFrames = max(1, packetBytes/d.frameSize)
	d.buf = make([]byte, int(d.packetFrames*d.frameSize)+slack)
	if random && dataBytes >= 0 {
		d.dataStart = counter.n - int64(br.Buffered())
		d.at = tagdata.WithReadContext(ctx, in.At)
		// A data chunk longer than the input still seeks, and reading
		// past the end of the input then fails.
		return &seekDemuxer{demuxer: d}, nil
	}
	return d, nil
}

// identify builds the stream from the header's format, through the
// registered mappings.
func identify(f streamFormat) (media.Stream, error) {
	body := appendFormat(waveFormat{
		tag: f.Tag, channels: f.Channels, rate: f.SampleRate, bits: f.Bits, valid: f.ValidBits, mask: f.ChannelMask,
	}, extensibleFormatSize)
	native := media.NativeStream{
		ID:      nativeID(f.Tag),
		Headers: [][]byte{body},
		Format: audio.Format{
			RateHz:   f.SampleRate,
			Layout:   audio.LayoutFromMask(f.Channels, f.ChannelMask),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: f.ValidBits},
		},
	}
	stream, match := media.Identify(Name, native)
	if match != media.Matched {
		// No mapping is registered for the format. The stream keeps its
		// native name and no codec.
		stream.Frames = media.NoTime
		stream.NativeID = native.ID
		stream.Format = native.Format
		stream.TimeBase = f.SampleRate
	}
	return stream, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// demuxer reads the data chunk forward in packets of whole frames.
type demuxer struct {
	ctx    context.Context
	stream media.Stream
	meta   tag.Metadata

	frameSize    int64
	packetFrames int64
	dataBytes    int64 // -1 when the data chunk's size is unknown.
	remaining    int64 // Bytes of the data chunk left, or -1.
	pos          int64 // Bytes of the data chunk delivered.
	limit        int
	packets      int
	terminal     error
	closed       bool

	r   *bufio.Reader // Forward reads.
	buf []byte

	// Random access to a sized data chunk.
	at        io.ReaderAt
	dataStart int64
}

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return []media.Stream{d.stream} }

func (d *demuxer) Metadata() tag.Metadata { return d.meta }

func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// ReadPacket returns the next packet of up to 32 KiB of whole frames.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return media.Packet{}, d.terminal
	}
	p, err := d.read()
	if err != nil {
		d.terminal = err
		if p.Duration == 0 {
			return media.Packet{}, err
		}
		// The whole frames before the cut go out first; the error follows.
	}
	return p, nil
}

// read returns the next packet. When the input ends early it returns the
// whole frames read together with the error.
func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.remaining == 0 {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.packets >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	target := d.buf[:d.packetFrames*d.frameSize]
	if d.remaining > 0 {
		target = target[:min(d.remaining, int64(len(target)))]
	}
	var n int
	var err error
	if d.at != nil {
		n, err = d.at.ReadAt(target, d.dataStart+d.pos)
		if n == len(target) {
			err = nil
		}
	} else {
		n, err = io.ReadFull(d.r, target)
	}
	if ctxErr := d.ctx.Err(); ctxErr != nil {
		return media.Packet{}, ctxErr
	}
	var endErr error
	if d.remaining > 0 {
		d.remaining -= int64(n)
		if errors.Is(err, io.EOF) {
			endErr = errorf("%w", io.ErrUnexpectedEOF)
		} else if err != nil {
			endErr = errorf("%w", err)
		}
	} else if err != nil {
		// The data chunk's size is unknown, so the input's end ends it.
		if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			endErr = errorf("%w", err)
		}
		d.remaining = 0
	}
	if rest := int64(n) % d.frameSize; rest != 0 {
		n -= int(rest)
		if endErr == nil {
			endErr = errorf("%w", io.ErrUnexpectedEOF)
		}
	}
	if n == 0 {
		if endErr != nil {
			return media.Packet{}, endErr
		}
		return media.Packet{}, io.EOF
	}
	p := media.Packet{
		Data:     d.buf[:n:len(d.buf)],
		PTS:      d.pos / d.frameSize,
		Duration: int64(n) / d.frameSize,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	if d.at != nil {
		p.Offset = d.dataStart + d.pos
	}
	d.pos += int64(n)
	d.packets++
	return p, endErr
}

// seekDemuxer adds exact frame seeks, for a sized data chunk on
// random-access input.
type seekDemuxer struct{ *demuxer }

// SeekPacket positions the next packet at frame pts, which every frame
// boundary allows.
func (d *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	frames := d.dataBytes / d.frameSize
	if stream != 0 || pts < 0 || pts > frames {
		return 0, errorf("%w: invalid seek to frame %d of %d in stream %d", media.ErrUnsupported, pts, frames, stream)
	}
	d.pos = pts * d.frameSize
	d.remaining = d.dataBytes - d.pos
	d.terminal = nil
	return pts, nil
}
