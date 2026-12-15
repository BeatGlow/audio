package flac

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxCommentBytes = 1 << 20
	seekPointSize   = 18
	maxSeekTable    = 1 << 22
	// placeholder is the sample number of a seek point that is not in use.
	placeholder = ^uint64(0)
)

var errMetadataLimit = errors.New("FLAC metadata limit exceeded")

// NewDemuxer implements media.DemuxContainer. Input with random access gets
// seeking and lazy frame counts, and other input reads forward only.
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
	var d media.Demuxer
	var err error
	if in.RandomAccess() {
		d, err = openRandom(ctx, in.At, in.Size, o)
	} else {
		d, err = openForward(ctx, in.Reader, o)
	}
	if err != nil {
		return nil, fmt.Errorf("flac: %w", err)
	}
	return d, nil
}

// demuxer is the forward-only demuxer. The random access one embeds it.
type demuxer struct {
	ctx     context.Context
	info    core.StreamHeader
	streams []media.Stream
	meta    tag.Metadata
	sp      *splitter
	limit   int
	read    int
}

var (
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
	_ media.StreamLengther = (*seekDemuxer)(nil)
)

// stream builds the stream from the STREAMINFO body and the channel tags.
func stream(body []byte, info core.StreamHeader, tags tagdata.Result) (media.Stream, error) {
	if info.SampleRate == 0 || info.BitDepth < 4 {
		return media.Stream{}, core.ErrUnsupported
	}
	layout, _ := core.ChannelLayoutFromTags(info.Channels, tags)
	native := media.NativeStream{
		ID:      NativeID,
		Headers: [][]byte{body},
		Format: audio.Format{
			RateHz:   info.SampleRate,
			Layout:   layout,
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: info.BitDepth},
		},
	}
	s, match := media.Identify(Name, native)
	if match != media.Matched {
		return media.Stream{}, fmt.Errorf("%w: no mapping for the stream", media.ErrUnsupported)
	}
	return s, nil
}

// fileMetadata keeps the tags the mode asks for.
func fileMetadata(tags tagdata.Result, mode media.MetadataMode) tag.Metadata {
	switch mode {
	case media.MetadataNone:
		return tag.Metadata{}
	case media.MetadataTextOnly:
		tags = tagdata.Result{Texts: tags.Texts}
	}
	return tags.Metadata()
}

// readFull fills p from offset. It reports io.ErrUnexpectedEOF when the input
// ends first.
func readFull(at io.ReaderAt, p []byte, offset int64) error {
	n, err := at.ReadAt(p, offset)
	switch {
	case n == len(p):
		return nil
	case err == nil || errors.Is(err, io.EOF):
		return io.ErrUnexpectedEOF
	}
	return err
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func openForward(ctx context.Context, r io.Reader, o media.DemuxOptions) (*demuxer, error) {
	counted := &countingReader{r: r}
	buffered := bufio.NewReaderSize(counted, 4<<10)
	var head [headSize]byte
	if _, err := io.ReadFull(buffered, head[:]); err != nil {
		return nil, err
	}
	info, err := core.ParseStreamHeader(head[:])
	if err != nil {
		return nil, err
	}
	var tags tagdata.Result
	if err := core.ReadStreamTags(buffered, info.LastMetadata, o.Metadata == media.MetadataAll, &tags); err != nil {
		return nil, err
	}
	s, err := stream(head[headSize-core.StreamInfoSize:], info, tags)
	if err != nil {
		return nil, err
	}
	setFrames(&s, info)
	d := &demuxer{ctx: ctx, info: info, streams: []media.Stream{s}, meta: fileMetadata(tags, o.Metadata), limit: o.PacketLimit}
	d.sp = newSplitter(buffered.Read, info)
	d.sp.offset = counted.n - int64(buffered.Buffered())
	return d, nil
}

func setFrames(s *media.Stream, info core.StreamHeader) {
	s.Frames = media.NoTime
	if info.TotalSamples != 0 {
		s.Frames = int64(info.TotalSamples)
	}
}

// openRandom reads the metadata blocks with random access.
func openRandom(ctx context.Context, at io.ReaderAt, size int64, o media.DemuxOptions) (*seekDemuxer, error) {
	var head [headSize]byte
	if size < int64(len(head)) {
		return nil, io.ErrUnexpectedEOF
	}
	if err := readFull(at, head[:], 0); err != nil {
		return nil, err
	}
	info, err := core.ParseStreamHeader(head[:])
	if err != nil {
		return nil, err
	}

	// Walk the blocks as the legacy decoder does. A malformed comment does
	// not stop playback, but a truncated block does. Only the comment and seek
	// table bodies are read, within the metadata budget.
	var layoutTags tagdata.Result
	var table []byte
	offset := int64(len(head))
	remaining := core.MetadataByteLimit
	for count, last := 1, info.LastMetadata; !last; count++ {
		if count == maxBlocks {
			return nil, errMetadataLimit
		}
		if size-offset < metadataHeaderSize {
			return nil, io.ErrUnexpectedEOF
		}
		var raw [metadataHeaderSize]byte
		if err := readFull(at, raw[:], offset); err != nil {
			return nil, err
		}
		kind := raw[0] & 0x7f
		length := int(raw[1])<<16 | int(raw[2])<<8 | int(raw[3])
		switch {
		case kind == 127:
			return nil, core.ErrUnsupported
		case kind == streamInfoMetadata:
			return nil, errors.New("duplicate FLAC STREAMINFO block")
		case int64(length) > size-offset-metadataHeaderSize:
			return nil, io.ErrUnexpectedEOF
		}
		last = raw[0]&0x80 != 0
		switch {
		case kind == vorbisMetadata && length <= min(maxCommentBytes, remaining):
			remaining -= length
			body := make([]byte, length)
			if err := readFull(at, body, offset+metadataHeaderSize); err != nil {
				return nil, err
			}
			_ = tagdata.ReadVorbisCommentBytes(body, &layoutTags)
		case kind == seekTableMetadata && length <= min(maxSeekTable, remaining) && length%seekPointSize == 0:
			remaining -= length
			table = make([]byte, length)
			if err := readFull(at, table, offset+metadataHeaderSize); err != nil {
				return nil, err
			}
		}
		offset += metadataHeaderSize + int64(length)
	}

	s, err := stream(head[headSize-core.StreamInfoSize:], info, layoutTags)
	if err != nil {
		return nil, err
	}
	setFrames(&s, info)
	var meta tag.Metadata
	if o.Metadata != media.MetadataNone {
		// As in the legacy decoder, malformed tags keep what was read.
		tags, _ := core.ReadTags(at, size)
		meta = fileMetadata(tags, o.Metadata)
	}

	d := &seekDemuxer{
		demuxer:    &demuxer{ctx: ctx, info: info, streams: []media.Stream{s}, meta: meta, limit: o.PacketLimit},
		at:         at,
		size:       size,
		firstFrame: offset,
		table:      parseSeekTable(table),
	}
	d.sp = newSplitter(d.reader(offset), info)
	d.sp.offset = offset
	return d, nil
}

// seekTableMetadata is the SEEKTABLE block type.
const seekTableMetadata = 3

// seekPoint is a frame start: its first sample, and its offset from the
// first frame.
type seekPoint struct{ sample, offset int64 }

// parseSeekTable keeps the points in use, in increasing order of sample.
func parseSeekTable(body []byte) []seekPoint {
	var points []seekPoint
	for ; len(body) >= seekPointSize; body = body[seekPointSize:] {
		sample := binary.BigEndian.Uint64(body)
		offset := binary.BigEndian.Uint64(body[8:])
		if sample == placeholder || sample > 1<<36 || offset > 1<<62 {
			continue
		}
		if n := len(points); n > 0 && int64(sample) <= points[n-1].sample {
			continue
		}
		points = append(points, seekPoint{int64(sample), int64(offset)})
	}
	return points
}

// Streams implements media.Demuxer.
func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the file-level tags.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates reports no in-band changes.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

// Close implements media.Demuxer.
func (d *demuxer) Close() error { return nil }

// ReadPacket returns the next frame. The data is valid until the next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, media.ErrPacketLimit
	}
	f, err := d.sp.next()
	if err != nil {
		if err == io.EOF {
			return media.Packet{}, io.EOF
		}
		return media.Packet{}, fmt.Errorf("flac: %w", err)
	}
	d.read++
	return media.Packet{
		Data:     f.data,
		PTS:      f.pts,
		Duration: int64(f.info.BlockSize),
		End:      media.NoTime,
		Sync:     true,
		Offset:   f.offset,
		Checked:  f.checked,
	}, nil
}
