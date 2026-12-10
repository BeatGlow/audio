package tta

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"

	"github.com/BeatGlow/audio"
	apetag "github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// NewDemuxer implements media.DemuxContainer. Random access adds seeking and
// the tags at the end of the file.
//
// [media.Stream.Config] is the file header and each packet is one frame with its
// CRC, so a decoder never needs the file. Every frame is a sync point. The
// trailing tags are an APEv2 tag (with cover art) or an ID3v1 tag.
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
	d := &demuxer{ctx: ctx, limit: o.PacketLimit}
	var file *io.SectionReader
	if in.RandomAccess() {
		file = io.NewSectionReader(in.At, 0, in.Size)
		d.at, d.r = file, file
	} else {
		if in.Reader == nil {
			return nil, errorf("nil input")
		}
		d.r = in.Reader
	}
	var head [headerSize]byte
	if _, err := io.ReadFull(d.r, head[:]); err != nil {
		return nil, errorf("header: %w", truncated(err))
	}
	h, err := parseHeader(head[:])
	if err != nil {
		return nil, err
	}
	d.h = h
	if err := d.readTable(in); err != nil {
		return nil, err
	}
	stream, match := media.Identify(Name, media.NativeStream{ID: NativeID, Headers: [][]byte{head[:]}})
	if match != media.Matched {
		return nil, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	d.streams = []media.Stream{stream}
	if file != nil && o.Metadata != media.MetadataNone {
		d.meta = readTags(file, o.Metadata)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return d, nil
}

func truncated(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// readTags reads the APE and ID3v1 tags at the end. A malformed tag does
// not stop playback and keeps what was read before it.
func readTags(file *io.SectionReader, mode media.MetadataMode) tag.Metadata {
	result, _ := apetag.ReadTags(file, file.Size())
	if mode == media.MetadataTextOnly {
		result = tagdata.Result{Texts: result.Texts}
	}
	return result.Metadata()
}

type demuxer struct {
	ctx     context.Context
	r       io.Reader
	at      io.ReaderAt // Nil for forward-only input.
	h       header
	streams []media.Stream
	meta    tag.Metadata
	limit   int

	sizes   []uint32
	offsets []int64 // Of each frame, and the end of the last, with random access.
	next    int
	read    int
	buf     []byte
	closed  bool
}

var (
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.StreamLengther = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

// readTable reads the seek table and checks it against the header and the
// size of the input.
func (d *demuxer) readTable(in media.Input) error {
	n := d.h.frames()
	start := int64(headerSize) + 4*n + 4
	if in.RandomAccess() && start > in.Size {
		return errorf("seek table of %d frames: %w", n, io.ErrUnexpectedEOF)
	}
	crc := crc32.NewIEEE()
	var chunk [4096]byte
	sizes := make([]uint32, 0, min(n, 1<<16))
	for left := 4 * n; left > 0; {
		got := chunk[:min(left, int64(len(chunk)))]
		if _, err := io.ReadFull(d.r, got); err != nil {
			return errorf("seek table: %w", truncated(err))
		}
		crc.Write(got)
		for i := 0; i < len(got); i += 4 {
			sizes = append(sizes, binary.LittleEndian.Uint32(got[i:]))
		}
		left -= int64(len(got))
	}
	var sum [4]byte
	if _, err := io.ReadFull(d.r, sum[:]); err != nil {
		return errorf("seek table: %w", truncated(err))
	}
	if crc.Sum32() != binary.LittleEndian.Uint32(sum[:]) {
		return errorf("%w: seek table CRC mismatch", audio.ErrFormat)
	}
	end := start
	for i, size := range sizes {
		if size < 5 || size > maxFrame {
			return errorf("%w: frame %d has %d bytes", audio.ErrFormat, i, size)
		}
		end += int64(size)
	}
	if in.RandomAccess() {
		if end > in.Size {
			return errorf("frames end at %d, the file has %d bytes: %w", end, in.Size, io.ErrUnexpectedEOF)
		}
		d.offsets = make([]int64, len(sizes)+1)
		pos := start
		for i, size := range sizes {
			d.offsets[i] = pos
			pos += int64(size)
		}
		d.offsets[len(sizes)] = pos
	}
	d.sizes = sizes
	return nil
}

func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the file-level tags.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates reports no in-band changes.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

// StreamLength returns the length of the stream in sample frames, which the
// header gives.
func (d *demuxer) StreamLength(stream int) (int64, bool) {
	if stream != 0 {
		return 0, false
	}
	return int64(d.h.samples), true
}

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// ReadPacket returns the next frame, with its CRC. Its data is borrowed until
// the next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.next >= len(d.sizes) {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	size := int(d.sizes[d.next])
	if cap(d.buf) < size {
		d.buf = make([]byte, size)
	}
	data := d.buf[:size]
	offset := int64(-1)
	var err error
	if d.at != nil {
		offset = d.offsets[d.next]
		_, err = d.at.ReadAt(data, offset)
	} else {
		_, err = io.ReadFull(d.r, data)
	}
	if err != nil {
		return media.Packet{}, errorf("frame %d: %w", d.next, truncated(err))
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	full := d.h.frameSamples()
	pts := int64(d.next) * full
	p := media.Packet{
		Data:     data,
		PTS:      pts,
		Duration: min(full, int64(d.h.samples)-pts),
		End:      media.NoTime,
		Sync:     true,
		Offset:   offset,
	}
	d.next++
	d.read++
	return p, nil
}

// SeekPacket lands on the start of the frame that holds pts. A target at or
// after the end lands at the end, where the next ReadPacket returns io.EOF.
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
	if d.at == nil {
		return 0, errorf("%w", media.ErrSeekRequired)
	}
	if pts >= int64(d.h.samples) {
		d.next = len(d.sizes)
		return int64(d.h.samples), nil
	}
	d.next = int(pts / d.h.frameSamples())
	return int64(d.next) * d.h.frameSamples(), nil
}
