package caf

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	fileHeaderSize  = 8
	chunkHeaderSize = 12
	// maxChunks bounds the chunks scanned before the file is called damaged.
	maxChunks = 4096
	// maxBody bounds the chunks held in memory, which in practice is a
	// packet table of a very long file.
	maxBody = 256 << 20
	// packetBytesMax is the largest packet of fixed-size units, as in the
	// AIFF and WAVE containers.
	packetBytesMax = 32 << 10
	// editCountSize is the edit count that starts the data chunk.
	editCountSize = 4
	unknownSize   = -1
)

// Probe implements media.DemuxContainer. It accepts a version 1 file whose
// first chunk is a usable desc chunk.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [fileHeaderSize + chunkHeaderSize + descSize]byte
	if size < int64(len(head)) {
		return false, nil
	}
	if _, err := r.ReadAt(head[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err
	}
	if string(head[:4]) != "caff" || binary.BigEndian.Uint16(head[4:]) != 1 ||
		string(head[8:12]) != "desc" || int64(binary.BigEndian.Uint64(head[12:])) < descSize {
		return false, nil
	}
	_, ok := parseDesc(head[fileHeaderSize+chunkHeaderSize:])
	return ok, nil
}

// NewDemuxer implements media.DemuxContainer. Fixed-size formats also open
// from forward-only input.
//
// The ALAC [media.Stream.Config] is the 24-byte ALACSpecificConfig, taken from
// the magic cookie with the frma and alac atom wrapping and the channel layout
// atom removed. The PCM integer widths are 1 to 4 bytes, and "pcm-f32" and
// "pcm-f64" come in both byte orders.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if o.TrackSelected {
		return nil, media.ErrTrackSelectionUnsupported
	}
	var f file
	var err error
	if in.RandomAccess() {
		err = f.scan(ctx, in.At, in.Size)
	} else {
		err = f.scanForward(ctx, in.Reader)
	}
	if err != nil {
		return nil, fmt.Errorf("caf: %w", err)
	}
	d, err := f.demuxer(ctx, in, o)
	if err != nil {
		return nil, fmt.Errorf("caf: %w", err)
	}
	if in.RandomAccess() {
		return &seekDemuxer{d}, nil
	}
	return d, nil
}

// file is what the chunks of a file say.
type file struct {
	desc       desc
	descBody   []byte
	chanBody   []byte
	kuki       []byte
	info       []byte
	pakt       []byte
	haveData   bool
	dataOffset int64 // Offset of the first audio byte, after the edit count.
	dataSize   int64 // Bytes of audio, or unknownSize.
}

func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// keep stores the body of a chunk the demuxer uses. The first desc chunk
// counts, and a later chunk of another type replaces an earlier one.
func (f *file) keep(kind string, body []byte) {
	switch kind {
	case "desc":
		if f.descBody == nil {
			f.descBody = body
		}
	case "chan":
		f.chanBody = body
	case "kuki":
		f.kuki = body
	case "info":
		f.info = body
	case "pakt":
		f.pakt = body
	}
}

func wanted(kind string) bool {
	switch kind {
	case "desc", "chan", "kuki", "info", "pakt":
		return true
	}
	return false
}

// scan walks the chunks of a random-access file. A truncated last chunk
// keeps what is there, so that a file cut off while it was recorded plays.
func (f *file) scan(ctx context.Context, at io.ReaderAt, size int64) error {
	var head [fileHeaderSize]byte
	if size < int64(len(head)) {
		return io.ErrUnexpectedEOF
	}
	if _, err := at.ReadAt(head[:], 0); err != nil {
		return noEOF(err)
	}
	if string(head[:4]) != "caff" || binary.BigEndian.Uint16(head[4:]) != 1 {
		return fmt.Errorf("%w: not a version 1 CAF file", media.ErrUnsupported)
	}
	pos := int64(fileHeaderSize)
	for n := 0; pos+chunkHeaderSize <= size; n++ {
		if n == maxChunks {
			return fmt.Errorf("%w: more than %d chunks", audio.ErrFormat, maxChunks)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var ch [chunkHeaderSize]byte
		if _, err := at.ReadAt(ch[:], pos); err != nil {
			return noEOF(err)
		}
		kind, length := string(ch[:4]), int64(binary.BigEndian.Uint64(ch[4:]))
		body := pos + chunkHeaderSize
		available := size - body
		if length == unknownSize || length > available {
			// Only the data chunk is allowed to run to the end of the
			// file, and a truncated chunk is cut there.
			length = available
			if length < 0 {
				break
			}
		}
		if length < 0 {
			return fmt.Errorf("%w: chunk %q has size %d", audio.ErrFormat, kind, length)
		}
		switch {
		case kind == "data":
			if !f.haveData && length >= editCountSize {
				f.haveData, f.dataOffset, f.dataSize = true, body+editCountSize, length-editCountSize
			}
		case wanted(kind):
			if length > maxBody {
				return fmt.Errorf("%w: chunk %q of %d bytes", audio.ErrFormat, kind, length)
			}
			b := make([]byte, length)
			if _, err := at.ReadAt(b, body); err != nil && (!errors.Is(err, io.EOF) || len(b) != 0) {
				return noEOF(err)
			}
			f.keep(kind, b)
		}
		pos = body + length
	}
	return f.parseDesc()
}

// scanForward reads the chunks before the data chunk from forward-only
// input and stops at the first byte of audio.
func (f *file) scanForward(ctx context.Context, r io.Reader) error {
	var head [fileHeaderSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return noEOF(err)
	}
	if string(head[:4]) != "caff" || binary.BigEndian.Uint16(head[4:]) != 1 {
		return fmt.Errorf("%w: not a version 1 CAF file", media.ErrUnsupported)
	}
	pos := int64(fileHeaderSize)
	for n := 0; ; n++ {
		if n == maxChunks {
			return fmt.Errorf("%w: more than %d chunks", audio.ErrFormat, maxChunks)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var ch [chunkHeaderSize]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return noEOF(err)
		}
		pos += chunkHeaderSize
		kind, length := string(ch[:4]), int64(binary.BigEndian.Uint64(ch[4:]))
		if kind == "data" {
			var edit [editCountSize]byte
			if length != unknownSize && length < editCountSize {
				return fmt.Errorf("%w: data chunk of %d bytes", audio.ErrFormat, length)
			}
			if _, err := io.ReadFull(r, edit[:]); err != nil {
				return noEOF(err)
			}
			f.haveData, f.dataOffset, f.dataSize = true, pos+editCountSize, unknownSize
			if length != unknownSize {
				f.dataSize = length - editCountSize
			}
			return f.parseDesc()
		}
		if length < 0 {
			return fmt.Errorf("%w: chunk %q has size %d", audio.ErrFormat, kind, length)
		}
		if wanted(kind) {
			if length > maxBody {
				return fmt.Errorf("%w: chunk %q of %d bytes", audio.ErrFormat, kind, length)
			}
			b := make([]byte, length)
			if _, err := io.ReadFull(r, b); err != nil {
				return noEOF(err)
			}
			f.keep(kind, b)
		} else if _, err := io.CopyN(io.Discard, r, length); err != nil {
			return noEOF(err)
		}
		pos += length
	}
}

func (f *file) parseDesc() error {
	d, ok := parseDesc(f.descBody)
	if !ok {
		return fmt.Errorf("%w: missing or invalid desc chunk", audio.ErrFormat)
	}
	f.desc = d
	return nil
}

// demuxer reads the packets of one stream. The packets are either runs of
// fixed-size units (PCM, G.711, IMA4), or the entries of a packet table.
type demuxer struct {
	ctx     context.Context
	at      io.ReaderAt // Nil for forward-only input.
	r       io.Reader
	streams []media.Stream
	meta    tag.Metadata
	limit   int
	read    int
	buf     []byte

	supported bool
	dataStart int64

	// Fixed-size units.
	unitBytes, unitFrames int64
	maxUnits              int64

	// Packet table: offsets has one more entry than there are packets, and
	// frames, when packets differ in length, the same.
	table           bool
	offsets         []int64
	frames          []int64
	framesPerPacket int64

	count int64 // Units or packets, or -1 when unknown.
	pos   int64 // Next unit or packet.
}

var (
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
)

// seekDemuxer is the demuxer of a random-access input, which can seek.
type seekDemuxer struct{ *demuxer }

func (f *file) demuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (*demuxer, error) {
	d := f.desc
	channels := int(d.channels)
	layout := decodeLayout(f.chanBody, channels)
	if layout == nil {
		layout = defaultLayout(channels)
	}
	native := media.NativeStream{
		ID:      d.format,
		Headers: [][]byte{f.descBody, f.kuki},
		Format:  audio.Format{Layout: layout},
	}
	stream, match := media.Identify(Name, native)
	m := &demuxer{ctx: ctx, at: in.At, r: in.Reader, limit: o.PacketLimit}
	if !in.RandomAccess() {
		m.at = nil
	}
	if o.Metadata != media.MetadataNone && f.info != nil {
		m.meta = parseInfo(f.info)
	}
	if match != media.Matched {
		// Keep the stream visible to Probe; reading its packets fails.
		stream.Format = audio.Format{RateHz: int(math.Round(d.rate)), Layout: layout}
		stream.TimeBase = stream.Format.RateHz
		m.streams = []media.Stream{stream}
		return m, nil
	}
	if !f.haveData {
		return nil, fmt.Errorf("%w: no data chunk", io.ErrUnexpectedEOF)
	}
	m.supported = true
	m.dataStart = f.dataOffset
	var pakt packetTable
	if f.pakt != nil {
		var err error
		if pakt, err = parsePakt(f.pakt, d); err != nil {
			return nil, err
		}
	}
	total, err := m.layout(f, pakt, in.RandomAccess())
	if err != nil {
		return nil, err
	}
	stream.Frames = total
	if f.pakt != nil {
		avail := int64(0)
		if total != media.NoTime {
			stream.PreSkip = min(max(int64(pakt.priming), 0), total)
			avail = total - stream.PreSkip
		}
		switch {
		case total == media.NoTime:
			stream.Frames = media.NoTime
			if pakt.valid > 0 {
				stream.Frames = pakt.valid
			}
		case pakt.valid > 0:
			stream.Frames = min(pakt.valid, avail)
		default:
			stream.Frames = max(avail-max(int64(pakt.remainder), 0), 0)
		}
	}
	m.streams = []media.Stream{stream}
	return m, nil
}

// layout sets up the packet model and returns the frames the packets hold
// in all, priming included, or NoTime when the data chunk has no size.
func (m *demuxer) layout(f *file, pakt packetTable, random bool) (int64, error) {
	d := f.desc
	size := f.dataSize
	if d.bytesPerPacket != 0 && d.framesPerPacket != 0 {
		m.unitBytes, m.unitFrames = int64(d.bytesPerPacket), int64(d.framesPerPacket)
		m.maxUnits = max(packetBytesMax/m.unitBytes, 1)
		m.count = -1
		if size != unknownSize {
			m.count = size / m.unitBytes
			return m.count * m.unitFrames, nil
		}
		return media.NoTime, nil
	}
	if f.pakt == nil {
		return 0, fmt.Errorf("%w: %s packets of variable size need a packet table", media.ErrUnsupported, d.format)
	}
	if !random {
		return 0, fmt.Errorf("%w: %s packets of variable size need a packet table, which can follow the audio", media.ErrSeekRequired, d.format)
	}
	// Whole packets that the data chunk holds.
	m.table = true
	m.framesPerPacket = int64(d.framesPerPacket)
	n := int64(len(pakt.offsets)) - 1
	for n > 0 && pakt.offsets[n] > size {
		n--
	}
	m.offsets = pakt.offsets[:n+1]
	m.count = n
	if pakt.frames != nil {
		m.frames = pakt.frames[:n+1]
		return m.frames[n], nil
	}
	return n * m.framesPerPacket, nil
}

func (m *demuxer) Streams() []media.Stream { return m.streams }

// Metadata returns the tags of the info chunk.
func (m *demuxer) Metadata() tag.Metadata { return m.meta }

// TakeMetadataUpdates reports no in-band changes.
func (m *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (m *demuxer) Close() error { return nil }

// ReadPacket returns up to 32 KiB of whole fixed-size units, or one packet of
// the packet table. The data is valid until the next call.
func (m *demuxer) ReadPacket() (media.Packet, error) {
	if err := m.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if !m.supported {
		return media.Packet{}, fmt.Errorf("caf: %w: format %q", media.ErrUnsupported, m.streams[0].NativeID)
	}
	if m.count >= 0 && m.pos >= m.count {
		return media.Packet{}, io.EOF
	}
	if m.limit > 0 && m.read >= m.limit {
		return media.Packet{}, media.ErrPacketLimit
	}
	var p media.Packet
	var err error
	if m.table {
		p, err = m.readTable()
	} else {
		p, err = m.readUnits()
	}
	if err != nil {
		return media.Packet{}, err
	}
	if err := m.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	m.read++
	return p, nil
}

func (m *demuxer) readTable() (media.Packet, error) {
	i := m.pos
	start, end := m.offsets[i], m.offsets[i+1]
	buf := m.grow(end - start)
	if _, err := m.at.ReadAt(buf, m.dataStart+start); err != nil && (!errors.Is(err, io.EOF) || len(buf) != 0) {
		return media.Packet{}, fmt.Errorf("caf: %w", noEOF(err))
	}
	pts, duration := i*m.framesPerPacket, m.framesPerPacket
	if m.frames != nil {
		pts, duration = m.frames[i], m.frames[i+1]-m.frames[i]
	}
	m.pos++
	return media.Packet{
		Data:     buf,
		PTS:      pts,
		Duration: duration,
		End:      media.NoTime,
		Sync:     true,
		Offset:   m.dataStart + start,
	}, nil
}

func (m *demuxer) readUnits() (media.Packet, error) {
	n := m.maxUnits
	if m.count >= 0 {
		n = min(n, m.count-m.pos)
	}
	buf := m.grow(n * m.unitBytes)
	start := m.pos * m.unitBytes
	var got int
	var err error
	if m.at != nil {
		got, err = m.at.ReadAt(buf, m.dataStart+start)
	} else {
		got, err = io.ReadFull(m.r, buf)
	}
	if got < len(buf) {
		if m.count >= 0 || err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			// A declared length that the input does not reach.
			if err == nil || errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return media.Packet{}, fmt.Errorf("caf: %w", err)
		}
		// An unfinished data chunk ends at the last whole unit.
		got -= got % int(m.unitBytes)
		if got == 0 {
			return media.Packet{}, io.EOF
		}
		buf = buf[:got]
		m.count = m.pos + int64(got)/m.unitBytes
	}
	units := int64(len(buf)) / m.unitBytes
	p := media.Packet{
		Data:     buf,
		PTS:      m.pos * m.unitFrames,
		Duration: units * m.unitFrames,
		End:      media.NoTime,
		Sync:     true,
		Offset:   m.dataStart + start,
	}
	m.pos += units
	return p, nil
}

func (m *demuxer) grow(n int64) []byte {
	if int64(cap(m.buf)) < n {
		m.buf = make([]byte, max(n, int64(2*cap(m.buf))))
	}
	return m.buf[:n]
}

// SeekPacket lands on the packet that holds pts: exactly for PCM and G.711,
// on the start of the packet for packet tables and IMA4.
func (s *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	m := s.demuxer
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	if stream != 0 {
		return 0, fmt.Errorf("caf: no stream %d", stream)
	}
	if !m.supported {
		return 0, fmt.Errorf("caf: %w: format %q", media.ErrUnsupported, m.streams[0].NativeID)
	}
	pts = max(pts, 0)
	switch {
	case !m.table:
		// A run of units reads from any unit boundary, but IMA4 groups
		// start on 64 frames, as in AIFF.
		unit := pts / m.unitFrames
		if m.count >= 0 {
			unit = min(unit, m.count)
		}
		m.pos = unit
		return unit * m.unitFrames, nil
	case m.frames != nil:
		i := sort.Search(len(m.frames), func(k int) bool { return m.frames[k] > pts }) - 1
		m.pos = int64(min(max(i, 0), int(m.count)))
		return m.frames[m.pos], nil
	}
	i := min(pts/m.framesPerPacket, m.count)
	m.pos = i
	return i * m.framesPerPacket, nil
}
