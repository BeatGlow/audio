package aiff

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	ima4adpcm "github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/iff"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// packetBytesMax is the largest packet of PCM, as in the legacy decoder's
// 32 KiB reads.
const packetBytesMax = 32 << 10

// Probe implements media.DemuxContainer. It accepts a FORM of type AIFF or
// AIFC with a COMM chunk that holds the common fields.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [iff.FileHeaderSize]byte
	if size < iff.FileHeaderSize {
		if media.CutShort(r, size, "FORM") {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(prefix[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err
	}
	if !matchPrefix(prefix[:], format) && !matchPrefix(prefix[:], aifcFormat) {
		return false, nil
	}
	var common [18]byte
	return iff.ReadChunk(r, size, "COMM", binary.BigEndian, common[:]) == len(common), nil
}

// NewDemuxer implements media.DemuxContainer. It needs random access.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if o.TrackSelected {
		return nil, media.ErrTrackSelectionUnsupported
	}
	if !in.RandomAccess() {
		return nil, fmt.Errorf("aiff: %w", media.ErrSeekRequired)
	}
	d, err := open(ctx, in.At, in.Size, o)
	if err != nil {
		return nil, fmt.Errorf("aiff: %w", err)
	}
	return d, nil
}

type demuxer struct {
	ctx     context.Context
	at      io.ReaderAt
	streams []media.Stream
	meta    tag.Metadata
	limit   int

	dataStart    int64 // Offset of the first sample in the input.
	dataBytes    int64
	packetBytes  int64
	packetFrames int64
	maxBytes     int64 // The largest packet.
	supported    bool

	pos  int64 // Bytes of sound data already read.
	read int
	buf  []byte
}

var (
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func open(ctx context.Context, at io.ReaderAt, size int64, o media.DemuxOptions) (*demuxer, error) {
	var prefix [iff.FileHeaderSize]byte
	if size < iff.FileHeaderSize {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := at.ReadAt(prefix[:], 0); err != nil {
		return nil, noEOF(err)
	}
	compressed := matchPrefix(prefix[:], aifcFormat)
	if !compressed && !matchPrefix(prefix[:], format) {
		return nil, fmt.Errorf("%w: not an AIFF file", media.ErrUnsupported)
	}
	var common [22]byte
	n := iff.ReadChunk(at, size, "COMM", binary.BigEndian, common[:])
	if n < 18 || compressed && n < len(common) {
		return nil, io.ErrUnexpectedEOF
	}
	channels := int(binary.BigEndian.Uint16(common[:]))
	rate := sampleRate(common[:])
	if channels == 0 && rate == 0 {
		// A zero COMM chunk is space reserved for a file that is still being
		// written or copied.
		return nil, fmt.Errorf("empty COMM chunk: %w", media.ErrNoAudio)
	}
	if channels < 1 || channels > maxChannels || rate == 0 {
		return nil, fmt.Errorf("%w: %d channels at %d Hz", media.ErrUnsupported, channels, rate)
	}
	code := codeNone
	if compressed {
		code = string(common[18:])
	}

	var chanData [ima4adpcm.MaxChannelChunkSize]byte
	layoutSize := iff.ReadChunk(at, size, ima4adpcm.ChannelChunk, binary.BigEndian, chanData[:])
	layout := ima4adpcm.DecodeLayout(chanData[:layoutSize], channels)
	if layout == nil {
		layout = ima4adpcm.DefaultLayout(channels)
	}
	bits := int(binary.BigEndian.Uint16(common[6:]))
	native := media.NativeStream{
		ID:     code,
		Format: audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits}},
	}
	stream, match := media.Identify(Name, native)
	d := &demuxer{ctx: ctx, at: at, limit: o.PacketLimit}
	if match != media.Matched {
		// Keep the stream visible to Probe; reading its packets fails.
		stream.Format.Layout = layout
		d.streams = []media.Stream{stream}
		d.meta = readTags(at, size, o.Metadata)
		return d, nil
	}
	d.supported = true
	d.packetFrames, d.packetBytes = packetShape(stream.Codec, channels, stream.Format.Encoding)
	d.maxBytes = max(packetBytesMax/d.packetBytes, 1) * d.packetBytes

	offset, length := iff.ChunkBounds(at, size, "SSND", binary.BigEndian)
	var sound [8]byte
	if length < int64(len(sound)) {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := at.ReadAt(sound[:], offset); err != nil {
		return nil, noEOF(err)
	}
	skip := int64(len(sound)) + int64(binary.BigEndian.Uint32(sound[:]))
	// COMM counts frames for PCM and G.711, and packet groups for IMA4.
	d.dataBytes = int64(binary.BigEndian.Uint32(common[2:])) * d.packetBytes
	if skip > length || d.dataBytes > length-skip {
		return nil, io.ErrUnexpectedEOF
	}
	d.dataStart = offset + skip
	stream.Frames = d.dataBytes / d.packetBytes * d.packetFrames
	stream.Sampler = readSampler(at, size)
	d.streams = []media.Stream{stream}
	d.meta = readTags(at, size, o.Metadata)
	return d, nil
}

// packetShape returns the frames and bytes of the smallest unit the
// container addresses: one frame of PCM, or one IMA4 group of 64 frames.
func packetShape(id media.CodecID, channels int, enc audio.Encoding) (frames, bytes int64) {
	switch id {
	case ima4:
		return ima4adpcm.IMA4Frames, int64(channels * ima4adpcm.IMA4Bytes)
	case alaw, mulaw:
		return 1, int64(channels)
	}
	return 1, int64(channels * width(enc.Bits))
}

// readTags reads the text and ID3 chunks. As in the legacy decoder, a
// malformed tag does not stop playback and keeps what was read before it.
func readTags(at io.ReaderAt, size int64, mode media.MetadataMode) tag.Metadata {
	if mode == media.MetadataNone {
		return tag.Metadata{}
	}
	result, _ := scanTags(at, size)
	if mode == media.MetadataTextOnly {
		result = tagdata.Result{Texts: result.Texts}
	}
	return result.Metadata()
}

func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the file-level tags.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates reports no in-band changes.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error { return nil }

// ReadPacket returns up to 32 KiB of whole frames, or whole IMA4 groups. The
// data is valid until the next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if !d.supported {
		return media.Packet{}, fmt.Errorf("aiff: %w: compression %q", media.ErrUnsupported, d.streams[0].NativeID)
	}
	if d.pos == d.dataBytes {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, media.ErrPacketLimit
	}
	n := min(d.maxBytes, d.dataBytes-d.pos)
	if int64(cap(d.buf)) < n {
		d.buf = make([]byte, d.maxBytes)
	}
	buf := d.buf[:n]
	got, err := d.at.ReadAt(buf, d.dataStart+d.pos)
	if err != nil && (got < len(buf) || !errors.Is(err, io.EOF)) {
		return media.Packet{}, fmt.Errorf("aiff: %w", noEOF(err))
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	p := media.Packet{
		Data:     buf,
		PTS:      d.pos / d.packetBytes * d.packetFrames,
		Duration: n / d.packetBytes * d.packetFrames,
		End:      media.NoTime,
		Sync:     true,
		Offset:   d.dataStart + d.pos,
	}
	d.pos += n
	d.read++
	return p, nil
}

// SeekPacket lands on the packet that holds pts. PCM lands exactly. IMA4
// lands on the start of a 64-frame group, and the reader drops the rest.
func (d *demuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if stream != 0 {
		return 0, fmt.Errorf("aiff: no stream %d", stream)
	}
	if !d.supported {
		return 0, fmt.Errorf("aiff: %w: compression %q", media.ErrUnsupported, d.streams[0].NativeID)
	}
	groups := d.dataBytes / d.packetBytes
	index := min(max(pts, 0)/d.packetFrames, groups)
	d.pos = index * d.packetBytes
	return index * d.packetFrames, nil
}
