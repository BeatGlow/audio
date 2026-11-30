package mp4

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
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

// Writer stores one progressive ALAC track in a seekable MP4 stream.
type Writer struct {
	dst         io.WriteSeeker
	mdat        int64
	mdatSize    uint64
	firstPacket uint32
	sizes       []uint32
	maxPacket   uint32
}

// StartWriter starts a standalone MP4 stream at start, the current position.
func StartWriter(dst io.WriteSeeker, start int64) (*Writer, error) {
	ftyp := AppendBox(nil, "ftyp", []byte("M4A \x00\x00\x00\x00M4A isommp42"))
	var mdat [16]byte
	binary.BigEndian.PutUint32(mdat[:], 1)
	copy(mdat[4:8], "mdat")
	if err := writeAll(dst, ftyp); err != nil {
		return nil, fmt.Errorf("write MP4 file type: %w", err)
	}
	if err := writeAll(dst, mdat[:]); err != nil {
		return nil, fmt.Errorf("write MP4 media header: %w", err)
	}
	return &Writer{
		dst:         dst,
		mdat:        start + int64(len(ftyp)),
		mdatSize:    uint64(len(mdat)),
		firstPacket: uint32(len(ftyp) + len(mdat)),
	}, nil
}

// Packets reports the number of packets written.
func (w *Writer) Packets() int { return len(w.sizes) }

// LargestPacket reports the maximum size written, for the codec configuration.
func (w *Writer) LargestPacket() uint32 { return w.maxPacket }

// WritePacket writes a complete ALAC packet and records its size.
func (w *Writer) WritePacket(packet []byte) error {
	if len(w.sizes) == MaxPackets || len(packet) == 0 || len(packet) > MaxPacketSize {
		return errLayout
	}
	if err := writeAll(w.dst, packet); err != nil {
		return fmt.Errorf("write ALAC packet %d: %w", len(w.sizes), err)
	}
	size := uint32(len(packet))
	w.sizes = append(w.sizes, size)
	w.maxPacket = max(w.maxPacket, size)
	w.mdatSize += uint64(size)
	return nil
}

// AudioDescription contains the native stream format and packet timing.
type AudioDescription struct {
	Rate                         uint32
	Channels, Depth              uint16
	Cookie                       []byte
	LayoutTag                    uint32 // Zero for the default mono or stereo layout.
	FramesPerPacket, FinalFrames uint32 // FinalFrames is zero for a full packet.
}

// Finish fixes the media extent and appends the movie and sample tables.
func (w *Writer) Finish(desc AudioDescription, userData []byte) error {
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

func (w *Writer) movie(desc AudioDescription, userData []byte) []byte {
	full := uint32(len(w.sizes))
	if desc.FinalFrames != 0 {
		full--
	}
	frames := uint64(full)*uint64(desc.FramesPerPacket) + uint64(desc.FinalFrames)
	m := make(movieBuilder, 0, 1024+len(w.sizes)*4+len(userData))
	movie := m.start("moov")
	m.movieHeader(desc.Rate, frames)
	track := m.start("trak")
	m.trackHeader(frames)
	media := m.start("mdia")
	m.mediaHeader(desc.Rate, frames)
	m.box("hdlr", []byte("\x00\x00\x00\x00\x00\x00\x00\x00soun"), make([]byte, 12), []byte("SoundHandler\x00"))
	info := m.start("minf")
	m.box("smhd", make([]byte, 8))
	dinf := m.start("dinf")
	dref := m.start("dref")
	m.words(0, 1)
	m.box("url ", []byte{0, 0, 0, 1}) // Data is in this file.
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
	at := m.start("mvhd")
	m.duration(0, nil, rate, frames)
	m.words(0x10000, 0x01000000, 0, 0) // Rate, volume and reserved fields.
	m.matrix()
	m.words(0, 0, 0, 0, 0, 0, 2) // Predefined fields and next track ID.
	m.end(at)
}

func (m *movieBuilder) trackHeader(frames uint64) {
	at := m.start("tkhd")
	m.duration(7, []uint32{1, 0}, 0, frames)
	m.words(0, 0, 0, 0x01000000) // Reserved fields, layer, group and volume.
	m.matrix()
	m.words(0, 0) // Width and height.
	m.end(at)
}

func (m *movieBuilder) mediaHeader(rate uint32, frames uint64) {
	at := m.start("mdhd")
	m.duration(0, nil, rate, frames)
	m.words(0x55c40000) // ISO 639-2 language "und", then reserved bits.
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

func (w *Writer) sampleTable(m *movieBuilder, desc AudioDescription, full uint32) {
	stbl := m.start("stbl")
	stsd := m.start("stsd")
	m.words(0, 1)
	m.sampleEntry(desc)
	m.end(stsd)

	stts := m.start("stts")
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
	m.end(stts)

	stsc := m.start("stsc")
	if len(w.sizes) != 0 {
		m.words(0, 1, 1, uint32(len(w.sizes)), 1)
	} else {
		m.words(0, 0)
	}
	m.end(stsc)
	stsz := m.start("stsz")
	m.words(0, 0, uint32(len(w.sizes)))
	m.words(w.sizes...)
	m.end(stsz)
	stco := m.start("stco")
	if len(w.sizes) != 0 {
		m.words(0, 1, w.firstPacket)
	} else {
		m.words(0, 0)
	}
	m.end(stco)
	m.end(stbl)
}

func (m *movieBuilder) sampleEntry(desc AudioDescription) {
	entry := m.start("alac")
	var header [28]byte
	binary.BigEndian.PutUint16(header[6:], 1) // Data reference index.
	binary.BigEndian.PutUint16(header[16:], desc.Channels)
	binary.BigEndian.PutUint16(header[18:], desc.Depth)
	if desc.Rate <= math.MaxUint16 {
		binary.BigEndian.PutUint32(header[24:], desc.Rate<<16)
	}
	*m = append(*m, header[:]...)
	m.box("alac", []byte{0, 0, 0, 0}, desc.Cookie)
	if desc.LayoutTag != 0 {
		layout := m.start("chan")
		m.words(0, desc.LayoutTag, 0, 0)
		m.end(layout)
	}
	m.end(entry)
}
