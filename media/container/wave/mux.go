package wave

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iff"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
)

// NewMuxer implements media.MuxContainer. A destination that cannot seek
// needs a declared frame count, because the sizes are written first;
// otherwise NewMuxer fails with media.ErrSeekRequired.
func (c Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	switch c.Signature {
	case Auto, RIFF, RF64, BW64:
	default:
		return nil, errorf("%w: container %q", media.ErrUnsupportedOption, c.Signature)
	}
	m := &muxer{ctx: ctx, w: w, c: c, opts: o}
	if !o.FramesKnown {
		seeker, ok := w.(io.WriteSeeker)
		if !ok {
			return nil, errorf("%w", media.ErrSeekRequired)
		}
		origin, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, errorf("%w: %w", media.ErrSeekRequired, err)
		}
		if origin < 0 {
			return nil, errorf("%w: negative writer position", media.ErrSeekRequired)
		}
		m.seeker, m.origin = seeker, origin
	}
	return m, nil
}

// muxer writes one PCM stream.
type muxer struct {
	ctx    context.Context
	w      io.Writer
	c      Container
	opts   media.MuxOptions
	seeker io.WriteSeeker // Set when the length is patched at the end.
	origin int64

	added     bool
	frameSize int64
	head      []byte
	setSizes  func(b []byte, fileSize, dataSize, frames int64)
	maxFrames int64
	frames    int64
	done      bool
}

// AddStream describes the single stream and writes the file header.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.done {
		return 0, errorf("%w", io.ErrClosedPipe)
	}
	if m.added {
		return 0, errorf("%w: WAVE holds one stream", media.ErrUnsupported)
	}
	if !m.c.Accepts(s.Codec) {
		return 0, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	var mp media.Mapping
	for _, candidate := range media.Mappings(Name) {
		if candidate.Codec() == s.Codec {
			mp = candidate
			break
		}
	}
	if mp == nil {
		return 0, errorf("%w: no mapping for codec %q", media.ErrUnsupported, s.Codec)
	}
	native, _, err := mp.Describe(s)
	if err != nil {
		return 0, err
	}
	body := native.Headers[0]
	f, _ := parseFormat(body)
	sp, _ := specFor(s.Codec)
	m.frameSize = int64(f.channels * sp.bits / 8)

	chunks := appendChunk(nil, "fmt ", body)
	factAt := 0
	if sp.tag != pcmTag && m.c.Signature != BW64 {
		factAt = len(chunks) + iff.HeaderSize
		chunks = appendChunk(chunks, "fact", make([]byte, 4))
	}
	id3, err := tagdata.EncodeID3(m.ctx, m.opts.Metadata, m.opts.Strict)
	if errors.Is(err, tagdata.ErrUnsupportedID3) {
		err = fmt.Errorf("%w: %w", media.ErrUnsupportedOption, err)
	}
	if err != nil {
		return 0, errorf("%w", err)
	}
	if len(id3) != 0 {
		chunks = appendChunk(chunks, tagdata.ID3ChunkName, id3)
	}
	var maxFileSize int64
	m.head, m.setSizes, maxFileSize = fileHeader(chunks, factAt, m.frameSize, m.opts.Frames, m.opts.FramesKnown, m.c.Signature)

	// The file ends on a word boundary after any final pad byte.
	maxLength := min(maxFileSize, math.MaxInt64-m.origin) &^ 1
	headLength := int64(len(m.head))
	if headLength > maxLength {
		return 0, errorf("%w: file header exceeds size limit", media.ErrFrameCount)
	}
	m.maxFrames = (maxLength - headLength) / m.frameSize
	if m.opts.FramesKnown && m.opts.Frames > m.maxFrames {
		return 0, errorf("%w: %d frames exceed the file size limit", media.ErrFrameCount, m.opts.Frames)
	}
	m.patch(m.opts.Frames) // Zero without a declared count.
	if err := writeAll(m.w, m.head); err != nil {
		return 0, errorf("%w", err)
	}
	m.added = true
	return 0, nil
}

// WritePacket appends packet samples to the data chunk.
func (m *muxer) WritePacket(p media.Packet) error {
	if m.done || !m.added {
		return errorf("%w", io.ErrClosedPipe)
	}
	if p.Stream != 0 {
		return errorf("%w: stream %d", media.ErrUnsupported, p.Stream)
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if int64(len(p.Data))%m.frameSize != 0 {
		return errorf("%w: packet of %d bytes is not whole %d-byte frames", audio.ErrFormat, len(p.Data), m.frameSize)
	}
	frames := int64(len(p.Data)) / m.frameSize
	if frames > m.maxFrames-m.frames {
		return errorf("%w: file size limit exceeded", media.ErrFrameCount)
	}
	if m.opts.FramesKnown && frames > m.opts.Frames-m.frames {
		return errorf("%w: more than the declared %d frames", media.ErrFrameCount, m.opts.Frames)
	}
	if err := writeAll(m.w, p.Data); err != nil {
		return errorf("%w", err)
	}
	m.frames += frames
	return nil
}

// Finish pads the data chunk and, on a seekable destination, rewrites the
// header with the final sizes.
func (m *muxer) Finish([]media.Stream) error {
	if m.done || !m.added {
		return errorf("%w", io.ErrClosedPipe)
	}
	m.done = true
	if m.opts.FramesKnown && m.frames != m.opts.Frames {
		return errorf("%w: wrote %d of the declared %d frames", media.ErrFrameCount, m.frames, m.opts.Frames)
	}
	dataSize := m.frames * m.frameSize
	if dataSize%2 != 0 {
		if err := writeAll(m.w, []byte{0}); err != nil {
			return errorf("%w", err)
		}
	}
	if m.seeker == nil {
		return nil
	}
	if err := seekTo(m.seeker, m.origin); err != nil {
		return errorf("%w", err)
	}
	m.patch(m.frames)
	if err := writeAll(m.w, m.head); err != nil {
		return errorf("%w", err)
	}
	end := m.origin + int64(len(m.head)) + dataSize + dataSize%2
	if err := seekTo(m.seeker, end); err != nil {
		return errorf("%w", err)
	}
	return nil
}

// Abort releases the muxer. Nothing more is written.
func (m *muxer) Abort() error {
	m.done = true
	return nil
}

func (m *muxer) patch(frames int64) {
	dataSize := frames * m.frameSize
	fileSize := int64(len(m.head)) + dataSize + dataSize%2
	m.setSizes(m.head, fileSize, dataSize, frames)
}

// appendChunk appends a complete word-aligned chunk.
func appendChunk(dst []byte, id string, data []byte) []byte {
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(len(data)))
	dst = append(dst, id...)
	dst = append(dst, size[:]...)
	dst = append(dst, data...)
	if len(data)%2 != 0 {
		dst = append(dst, 0)
	}
	return dst
}

// fileHeader builds the bytes before the first frame. With a signature of
// Auto and a length that may not fit RIFF, it reserves a JUNK chunk that
// becomes ds64 when the file needs 64-bit sizes.
func fileHeader(chunks []byte, factAt int, frameBytes, frames int64, known bool, signature Signature) (
	head []byte, setSizes func(b []byte, fileSize, dataSize, frames int64), maxFileSize int64,
) {
	const riffMaxLength = math.MaxUint32 + 8
	const unextendedOverhead = iff.FileHeaderSize + iff.HeaderSize
	// Round the RIFF size cap down for the final word-alignment byte.
	maxRIFFFrames := (int64(riffMaxLength&^1) - int64(len(chunks)) - unextendedOverhead) / frameBytes
	reserve64 := signature == RF64 || signature == BW64 ||
		signature == Auto && (!known || frames > maxRIFFFrames)

	order := binary.LittleEndian
	encoded := []byte("RIFF\x00\x00\x00\x00WAVE")
	maxFileSize = int64(riffMaxLength)
	if reserve64 {
		encoded = appendChunk(encoded, "JUNK", make([]byte, ds64Size))
		maxFileSize = maxDataSize
	}
	if factAt != 0 {
		factAt += len(encoded)
	}
	encoded = append(encoded, chunks...)
	dataAt := len(encoded) + 4
	encoded = append(encoded, "data\x00\x00\x00\x00"...)
	setSizes = func(b []byte, fileSize, dataSize, frames int64) {
		riffSize := fileSize - 8
		if factAt != 0 {
			order.PutUint32(b[factAt:], uint32(min(frames, math.MaxUint32)))
		}
		if reserve64 && (signature != Auto || riffSize >= size64) {
			sig := string(signature)
			if signature == Auto {
				sig = sigRF64
			}
			copy(b, sig)
			copy(b[iff.FileHeaderSize:], ds64Chunk)
			ds64 := b[iff.FileHeaderSize+iff.HeaderSize:]
			order.PutUint64(ds64[0:], uint64(riffSize))
			order.PutUint64(ds64[8:], uint64(dataSize))
			if sig == sigRF64 {
				order.PutUint64(ds64[16:], uint64(frames))
			}
			order.PutUint32(b[4:], size64)
			order.PutUint32(b[dataAt:], size64)
			return
		}
		order.PutUint32(b[4:], uint32(riffSize))
		order.PutUint32(b[dataAt:], uint32(dataSize))
	}
	return encoded, setSizes, maxFileSize
}

func seekTo(s io.Seeker, offset int64) error {
	got, err := s.Seek(offset, io.SeekStart)
	if err == nil && got != offset {
		err = fmt.Errorf("seek to file offset %d reached %d", offset, got)
	}
	return err
}

func writeAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}
