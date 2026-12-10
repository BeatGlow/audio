package aiff

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"

	ima4adpcm "github.com/BeatGlow/audio/internal/aiff"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iff"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
)

// maxFileSize is the largest FORM the 32-bit sizes can describe.
const maxFileSize = math.MaxInt32 + 8

// formatVersion is the AIFF-C format version 1 timestamp of FVER.
const formatVersion = 0xa2805140

// descriptions are the Pascal strings that follow the compression code.
var descriptions = map[string]string{
	codeNone:  "not compressed",
	codeTwos:  "big-endian PCM",
	codeSowt:  "little-endian PCM",
	codeFloat: "32-bit floating point",
	codeDbl:   "64-bit floating point",
	codeALaw:  "A-law 2:1",
	codeULaw:  "mu-law 2:1",
	codeIMA4:  "IMA 4:1",
}

// NewMuxer implements media.MuxContainer. Without a declared frame count the
// destination must be an io.WriteSeeker, because Finish patches the sizes.
func (p *Profile) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	m := &muxer{ctx: ctx, w: w, p: p, opts: o}
	if !o.FramesKnown {
		seeker, ok := w.(io.WriteSeeker)
		if !ok {
			return nil, fmt.Errorf("aiff: %w", media.ErrSeekRequired)
		}
		origin, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, fmt.Errorf("aiff: %w: %w", media.ErrSeekRequired, err)
		}
		if origin < 0 {
			return nil, fmt.Errorf("aiff: %w: negative writer position", media.ErrSeekRequired)
		}
		m.seeker, m.origin = seeker, origin
	} else if o.Frames < 0 {
		return nil, fmt.Errorf("aiff: %w: %d", media.ErrFrameCount, o.Frames)
	}
	tags, err := tagdata.EncodeID3(ctx, o.Metadata, o.Strict)
	if errors.Is(err, tagdata.ErrUnsupportedID3) {
		err = fmt.Errorf("%w: %w", media.ErrUnsupportedOption, err)
	}
	if err != nil {
		return nil, fmt.Errorf("aiff: %w", err)
	}
	m.tags = tags
	return m, nil
}

type muxer struct {
	ctx    context.Context
	w      io.Writer
	seeker io.WriteSeeker
	origin int64
	p      *Profile
	opts   media.MuxOptions
	tags   []byte

	added      bool
	header     []byte
	frameAt    int // Offset of the COMM frame count in header.
	dataSizeAt int // Offset of the SSND size in header.

	packetBytes  int64
	packetFrames int64
	maxData      int64
	dataBytes    int64
	finished     bool
}

// AddStream writes the header. The container holds one stream.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.added {
		return 0, fmt.Errorf("aiff: %w: one stream per file", media.ErrUnsupported)
	}
	native, _, err := m.p.describe(s)
	if err != nil {
		return 0, err
	}
	f := native.Format
	m.packetFrames, m.packetBytes = packetShape(s.Codec, len(f.Layout), f.Encoding)
	m.buildHeader(native, s.Codec)

	// The file ends on a word boundary after any final pad byte.
	limit := min(int64(maxFileSize), math.MaxInt64-m.origin) &^ 1
	head := int64(len(m.header))
	if head > limit {
		return 0, fmt.Errorf("aiff: %w: file header exceeds size limit", media.ErrFrameCount)
	}
	packets := (limit - head) / m.packetBytes
	m.maxData = packets * m.packetBytes
	var dataSize int64
	if m.opts.FramesKnown {
		groups := m.opts.Frames / m.packetFrames
		if m.opts.Frames%m.packetFrames != 0 {
			groups++
		}
		if groups > packets {
			return 0, fmt.Errorf("aiff: %w: %d frames exceed file size limit", media.ErrFrameCount, m.opts.Frames)
		}
		dataSize = groups * m.packetBytes
	}
	m.setSizes(dataSize)
	if err := m.write(m.header); err != nil {
		return 0, err
	}
	m.added = true
	return 0, nil
}

// buildHeader lays out FORM, FVER, COMM, CHAN, ID3 and the SSND header, in
// the order the legacy encoder writes them.
func (m *muxer) buildHeader(native media.NativeStream, codec media.CodecID) {
	f := native.Format
	order := binary.BigEndian
	common := make([]byte, 18)
	order.PutUint16(common[0:], uint16(len(f.Layout)))
	order.PutUint16(common[6:], uint16(f.Encoding.Bits))
	// Extended precision has a biased exponent and an explicit integer bit.
	rate := uint64(f.RateHz)
	width := bits.Len64(rate)
	order.PutUint16(common[8:], uint16(16383+width-1))
	order.PutUint64(common[10:], rate<<(64-width))

	h := []byte("FORM\x00\x00\x00\x00AIFF")
	if m.p.aifc {
		copy(h[8:], aifcFormat)
		h = appendChunk(h, order, "FVER", order.AppendUint32(nil, formatVersion))
		name := descriptions[native.ID]
		common = append(common, native.ID...)
		common = append(common, byte(len(name)))
		common = append(common, name...)
		// AIFF-C pads the Pascal string itself to an even byte count.
		if (1+len(name))%2 != 0 {
			common = append(common, 0)
		}
	}
	m.frameAt = len(h) + iff.HeaderSize + 2
	h = appendChunk(h, order, "COMM", common)
	// The layout was checked by describe.
	if layout, _ := ima4adpcm.EncodeLayout(f.Layout); len(layout) != 0 {
		h = appendChunk(h, order, ima4adpcm.ChannelChunk, layout)
	}
	if len(m.tags) != 0 {
		h = appendChunk(h, order, tagdata.ID3ChunkName, m.tags)
	}
	m.dataSizeAt = len(h) + 4
	h = append(h, "SSND\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	m.header = h
}

// setSizes fills the FORM size, the COMM count and the SSND size. COMM
// counts frames for PCM and G.711, and groups of channel packets for IMA4;
// both are the data size over the packet size.
func (m *muxer) setSizes(dataSize int64) {
	order := binary.BigEndian
	fileSize := int64(len(m.header)) + dataSize + dataSize%2
	order.PutUint32(m.header[4:], uint32(fileSize-8))
	order.PutUint32(m.header[m.frameAt:], uint32(dataSize/m.packetBytes))
	order.PutUint32(m.header[m.dataSizeAt:], uint32(dataSize+8))
}

// WritePacket writes whole packets: frames of PCM or G.711, or groups of
// IMA4 channel packets. It writes before it returns.
func (m *muxer) WritePacket(p media.Packet) error {
	if !m.added || m.finished {
		return errors.New("aiff: no open stream")
	}
	if p.Stream != 0 {
		return fmt.Errorf("aiff: no stream %d", p.Stream)
	}
	n := int64(len(p.Data))
	if n%m.packetBytes != 0 {
		return fmt.Errorf("aiff: %w: packet of %d bytes is not a whole number of %d-byte frames", audio.ErrFormat, n, m.packetBytes)
	}
	if n > m.maxData-m.dataBytes {
		return fmt.Errorf("aiff: %w: file size limit exceeded", media.ErrFrameCount)
	}
	if err := m.write(p.Data); err != nil {
		return err
	}
	m.dataBytes += n
	return nil
}

// Finish pads the sound data to a word boundary. When the length was not
// declared, it patches the sizes in the header.
func (m *muxer) Finish([]media.Stream) error {
	if !m.added || m.finished {
		return errors.New("aiff: no open stream")
	}
	m.finished = true
	if m.opts.FramesKnown {
		groups := m.opts.Frames / m.packetFrames
		if m.opts.Frames%m.packetFrames != 0 {
			groups++
		}
		if m.dataBytes != groups*m.packetBytes {
			return fmt.Errorf("aiff: %w: wrote %d bytes for %d declared frames", media.ErrFrameCount, m.dataBytes, m.opts.Frames)
		}
	}
	if m.dataBytes%2 != 0 {
		if err := m.write([]byte{0}); err != nil {
			return err
		}
	}
	if m.seeker == nil {
		return nil
	}
	if err := m.seek(m.origin); err != nil {
		return err
	}
	m.setSizes(m.dataBytes)
	if err := m.write(m.header); err != nil {
		return err
	}
	return m.seek(m.origin + int64(len(m.header)) + m.dataBytes + m.dataBytes%2)
}

// Abort leaves the file as written so far.
func (m *muxer) Abort() error {
	m.finished = true
	return nil
}

func (m *muxer) write(data []byte) error {
	n, err := m.w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}

func (m *muxer) seek(offset int64) error {
	got, err := m.seeker.Seek(offset, io.SeekStart)
	if err == nil && got != offset {
		err = fmt.Errorf("aiff: seek to offset %d reached %d", offset, got)
	}
	return err
}

// appendChunk appends a complete word-aligned chunk to a file header.
func appendChunk(dst []byte, order binary.ByteOrder, id string, data []byte) []byte {
	var size [4]byte
	order.PutUint32(size[:], uint32(len(data)))
	dst = append(dst, id...)
	dst = append(dst, size[:]...)
	dst = append(dst, data...)
	if len(data)%2 != 0 {
		dst = append(dst, 0)
	}
	return dst
}
