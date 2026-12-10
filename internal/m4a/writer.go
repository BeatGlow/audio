package m4a

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

const (
	boxMovieHeader   = "mvhd"
	boxTrackHeader   = "tkhd"
	boxMediaHeader   = "mdhd"
	boxHandler       = "hdlr"
	boxSoundHeader   = "smhd"
	boxDataInfo      = "dinf"
	boxDataReference = "dref"
	boxDataURL       = "url "
	boxSampleTiming  = "stts"
	boxChannelLayout = "chan"

	brandM4A          = "M4A "
	brandISO          = "isom"
	brandMP42         = "mp42"
	audioHandler      = "soun"
	audioHandlerName  = "SoundHandler\x00"
	undefinedLanguage = 0x55c40000 // ISO 639-2 code for "und" and reserved bits.

	audioHandlerHeader = "\x00\x00\x00\x00\x00\x00\x00\x00" + audioHandler
	fileTypeHeader     = "\x00\x00\x00\x1c" + boxFileType + brandM4A +
		"\x00\x00\x00\x00" + brandM4A + brandISO + brandMP42
	mediaDataHeader = "\x00\x00\x00\x01" + boxMediaData + "\x00\x00\x00\x00\x00\x00\x00\x00"
)

// AppendBox appends a standard 32-bit box and its payload parts. Callers
// supply a four-byte type and keep the payload below a movie's size limit.
func AppendBox(dst []byte, kind string, parts ...[]byte) []byte {
	size := 8
	for _, part := range parts {
		size += len(part)
	}
	dst = binary.BigEndian.AppendUint32(dst, uint32(size))
	dst = append(dst, kind...)
	for _, part := range parts {
		dst = append(dst, part...)
	}
	return dst
}

func writeAll(dst io.Writer, data []byte) error {
	n, err := dst.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// Writer stores one progressive audio track in a seekable MP4 stream.
type Writer struct {
	dst         io.WriteSeeker
	mdat        int64
	mdatSize    uint64
	firstPacket uint32
	sizes       packetSizes
	packets     int
	maxPacket   uint32
}

// StartWriter starts a standalone MP4 stream at start, the current position.
func StartWriter(dst io.WriteSeeker, start int64) (*Writer, error) {
	// Coalesce the initial file-type and extended media headers.
	if err := writeAll(dst, []byte(fileTypeHeader+mediaDataHeader)); err != nil {
		return nil, fmt.Errorf("write MP4 headers: %w", err)
	}
	return &Writer{
		dst:         dst,
		mdat:        start + int64(len(fileTypeHeader)),
		mdatSize:    uint64(len(mediaDataHeader)),
		firstPacket: uint32(len(fileTypeHeader) + len(mediaDataHeader)),
	}, nil
}

// WritePacket writes one complete codec packet and records its size.
func (w *Writer) WritePacket(packet []byte) error {
	if w.packets == MaxPackets || len(packet) == 0 || len(packet) > MaxPacketSize {
		return errLayout
	}
	if err := writeAll(w.dst, packet); err != nil {
		return fmt.Errorf("write MP4 audio packet %d: %w", w.packets, err)
	}
	size := uint32(len(packet))
	w.sizes.add(w.packets, size)
	w.packets++
	w.maxPacket = max(w.maxPacket, size)
	w.mdatSize += uint64(size)
	return nil
}

const (
	inlinePacketSizes  = 32
	sizeTablePageBytes = 16 << 10
)

// packetSizes records sizes in MP4 byte order. Short files need no separate
// index allocation. Longer streams add fixed-size pages without repeatedly
// copying the accumulated index as it grows. Pages start small so a file
// that just exceeds the inline capacity does not allocate a full page.
type packetSizes struct {
	inline [inlinePacketSizes * 4]byte
	pages  [][]byte
	tail   []byte
}

func (p *packetSizes) add(packet int, size uint32) {
	if packet < inlinePacketSizes {
		binary.BigEndian.PutUint32(p.inline[packet*4:], size)
		return
	}
	if len(p.tail) == cap(p.tail) {
		if len(p.tail) != 0 {
			p.pages = append(p.pages, p.tail)
		}
		next := min(sizeTablePageBytes, max(inlinePacketSizes*4, cap(p.tail)*2))
		p.tail = make([]byte, 0, next)
	}
	p.tail = binary.BigEndian.AppendUint32(p.tail, size)
}

func (p *packetSizes) appendTo(dst []byte, packets int) []byte {
	dst = append(dst, p.inline[:min(packets, inlinePacketSizes)*4]...)
	for _, page := range p.pages {
		dst = append(dst, page...)
	}
	return append(dst, p.tail...)
}

// AudioDescription contains the native stream format and packet timing.
type AudioDescription struct {
	Rate                         uint32
	Channels, Depth              uint16
	Cookie                       []byte
	LayoutTag                    uint32 // Zero for the default mono or stereo layout.
	FramesPerPacket, FinalFrames uint32 // FinalFrames is zero for a full packet.
}

// Finish fixes the media extent and appends the ALAC movie and sample tables.
func (w *Writer) Finish(desc AudioDescription, userData []byte) error {
	return w.finish(trackDescription{AudioDescription: desc}, userData)
}

type trackDescription struct {
	AudioDescription
	esds         []byte
	dfLa         []byte // The body of the dfLa box of a FLAC track.
	runs         []TimeRun
	priming      uint32
	presentation uint64
}

func (w *Writer) finish(desc trackDescription, userData []byte) error {
	if _, err := w.dst.Seek(w.mdat+8, io.SeekStart); err != nil {
		return fmt.Errorf("seek MP4 media size: %w", err)
	}
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], w.mdatSize)
	if err := writeAll(w.dst, size[:]); err != nil {
		return fmt.Errorf("write MP4 media size: %w", err)
	}
	if _, err := w.dst.Seek(w.mdat+int64(w.mdatSize), io.SeekStart); err != nil {
		return fmt.Errorf("seek MP4 movie: %w", err)
	}
	if err := writeAll(w.dst, w.movie(desc, userData)); err != nil {
		return fmt.Errorf("write MP4 movie: %w", err)
	}
	return nil
}

// movieBuilder nests boxes without copying each child into each ancestor.
type movieBuilder []byte

func (m *movieBuilder) start(kind string) int {
	offset := len(*m)
	*m = AppendBox(*m, kind)
	return offset
}

func (m *movieBuilder) end(offset int) {
	binary.BigEndian.PutUint32((*m)[offset:], uint32(len(*m)-offset))
}

func (m *movieBuilder) box(kind string, parts ...[]byte) {
	*m = AppendBox(*m, kind, parts...)
}

func (m *movieBuilder) words(values ...uint32) {
	for _, v := range values {
		*m = binary.BigEndian.AppendUint32(*m, v)
	}
}

func (w *Writer) movie(desc trackDescription, userData []byte) []byte {
	full := uint32(w.packets)
	if desc.FinalFrames != 0 {
		full--
	}
	mediaFrames := uint64(full)*uint64(desc.FramesPerPacket) + uint64(desc.FinalFrames)
	if desc.dfLa != nil {
		mediaFrames = 0
		for _, r := range desc.runs {
			mediaFrames += uint64(r.Count) * uint64(r.Delta)
		}
	}
	presentationFrames := mediaFrames
	if desc.esds != nil {
		presentationFrames = desc.presentation
	}
	m := make(movieBuilder, 0, 768+w.packets*4+len(userData))
	movie := m.start(boxMovie)
	m.movieHeader(desc.Rate, presentationFrames)
	track := m.start(boxTrack)
	m.trackHeader(presentationFrames)
	if desc.priming != 0 || presentationFrames != mediaFrames {
		m.editList(desc.priming, presentationFrames)
	}
	media := m.start(boxMedia)
	m.mediaHeader(desc.Rate, mediaFrames)
	m.box(boxHandler, []byte(audioHandlerHeader), make([]byte, 12), []byte(audioHandlerName))
	info := m.start(boxMediaInfo)
	m.box(boxSoundHeader, make([]byte, 8))
	dinf := m.start(boxDataInfo)
	dref := m.start(boxDataReference)
	m.words(0, 1)
	m.box(boxDataURL, []byte{0, 0, 0, 1}) // Data is in this file.
	m.end(dref)
	m.end(dinf)

	w.sampleTable(&m, desc, full)
	m.end(info)
	m.end(media)
	m.end(track)
	m = append(m, userData...)
	m.end(movie)
	return m
}

func (m *movieBuilder) movieHeader(rate uint32, frames uint64) {
	at := m.start(boxMovieHeader)
	m.duration(0, nil, rate, frames)
	m.words(0x10000, 0x01000000, 0, 0) // Rate, volume and reserved fields.
	m.matrix()
	m.words(0, 0, 0, 0, 0, 0, 2) // Predefined fields and next track ID.
	m.end(at)
}

func (m *movieBuilder) trackHeader(frames uint64) {
	at := m.start(boxTrackHeader)
	m.duration(7, []uint32{1, 0}, 0, frames)
	m.words(0, 0, 0, 0x01000000) // Reserved fields, layer, group and volume.
	m.matrix()
	m.words(0, 0) // Width and height.
	m.end(at)
}

func (m *movieBuilder) mediaHeader(rate uint32, frames uint64) {
	at := m.start(boxMediaHeader)
	m.duration(0, nil, rate, frames)
	m.words(undefinedLanguage)
	m.end(at)
}

// duration writes a FullBox prefix followed by zero timestamps and duration.
// Track headers supply track ID fields in place of the media time scale.
func (m *movieBuilder) duration(flags uint32, trackFields []uint32, rate uint32, frames uint64) {
	wide := frames > math.MaxUint32
	if wide {
		m.words(0x01000000|flags, 0, 0, 0, 0)
	} else {
		m.words(flags, 0, 0)
	}
	if trackFields != nil {
		m.words(trackFields...)
	} else {
		m.words(rate)
	}
	if wide {
		m.words(uint32(frames >> 32))
	}
	m.words(uint32(frames))
}

func (m *movieBuilder) matrix() {
	m.words(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)
}

func (w *Writer) sampleTable(m *movieBuilder, desc trackDescription, full uint32) {
	stbl := m.start(boxSampleTable)
	stsd := m.start(boxSampleDescription)
	m.words(0, 1)
	m.sampleEntry(desc)
	m.end(stsd)

	stts := m.start(boxSampleTiming)
	if desc.dfLa != nil {
		m.words(0, uint32(len(desc.runs)))
		for _, r := range desc.runs {
			m.words(r.Count, r.Delta)
		}
	} else {
		runs := uint32(0)
		if full != 0 {
			runs++
		}
		if desc.FinalFrames != 0 {
			runs++
		}
		m.words(0, runs)
		if full != 0 {
			m.words(full, desc.FramesPerPacket)
		}
		if desc.FinalFrames != 0 {
			m.words(1, desc.FinalFrames)
		}
	}
	m.end(stts)

	stsc := m.start(boxSampleToChunk)
	if w.packets != 0 {
		m.words(0, 1, 1, uint32(w.packets), 1)
	} else {
		m.words(0, 0)
	}
	m.end(stsc)
	stsz := m.start(boxSampleSize)
	m.words(0, 0, uint32(w.packets))
	*m = w.sizes.appendTo(*m, w.packets)
	m.end(stsz)
	stco := m.start(boxChunkOffset)
	if w.packets != 0 {
		m.words(0, 1, w.firstPacket)
	} else {
		m.words(0, 0)
	}
	m.end(stco)
	if desc.esds != nil && w.packets != 0 {
		m.rollGroup(uint32(w.packets))
	}
	m.end(stbl)
}

func (m *movieBuilder) sampleEntry(desc trackDescription) {
	kind := boxALAC
	switch {
	case desc.esds != nil:
		kind = boxAAC
	case desc.dfLa != nil:
		kind = boxFLAC
	}
	entry := m.start(kind)
	var header [28]byte
	binary.BigEndian.PutUint16(header[6:], 1) // Data reference index.
	binary.BigEndian.PutUint16(header[16:], desc.Channels)
	binary.BigEndian.PutUint16(header[18:], desc.Depth)
	if desc.Rate <= math.MaxUint16 {
		binary.BigEndian.PutUint32(header[24:], desc.Rate<<16)
	}
	*m = append(*m, header[:]...)
	switch {
	case desc.esds != nil:
		m.box(boxESDescriptor, []byte{0, 0, 0, 0}, desc.esds)
	case desc.dfLa != nil:
		m.box(boxFLACConfig, desc.dfLa)
	default:
		m.box(boxALAC, []byte{0, 0, 0, 0}, desc.Cookie)
	}
	if desc.LayoutTag != 0 {
		layout := m.start(boxChannelLayout)
		m.words(0, desc.LayoutTag, 0, 0)
		m.end(layout)
	}
	m.end(entry)
}
