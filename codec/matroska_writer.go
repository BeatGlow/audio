package codec

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// MatroskaTrack describes one audio track using a Matroska codec mapping.
// CodecPrivate holds the mapping's initialization data, such as OpusHead
// or the FLAC marker and metadata blocks.
type MatroskaTrack struct {
	CodecID          string
	CodecPrivate     []byte
	SampleRate       int
	OutputSampleRate int
	Channels         int
	BitDepth         int
	CodecDelay       time.Duration
	SeekPreRoll      time.Duration
}

// MatroskaWriteOptions selects the container profile and its text metadata.
// The zero value writes Matroska. WebM accepts Opus and Vorbis tracks.
type MatroskaWriteOptions struct {
	WebM           bool
	Metadata       tag.Metadata
	StrictMetadata bool
}

// MatroskaAudioPacket is one complete codec frame. Timestamp is the block
// start before subtracting the track's CodecDelay. Duration is the decoded
// length before trimming and is used to calculate the segment duration.
// DiscardPadding trims the end for positive values and the start for negative.
type MatroskaAudioPacket struct {
	Data           []byte
	Timestamp      time.Duration
	Duration       time.Duration
	DiscardPadding time.Duration
	// Dependent marks a packet that cannot be used as a random access point.
	Dependent bool
}

// MatroskaWriter muxes one Matroska or WebM audio track. It copies packet data
// during WritePacket. Call Finish to flush the last cluster. The caller owns
// the destination. Serialize calls to the writer.
type MatroskaWriter struct {
	out             io.Writer
	seeker          io.WriteSeeker
	origin, written int64
	segmentSize     int64
	durationOffset  int64
	cluster         []byte
	clusterTick     int64
	lastTimestamp   time.Duration
	duration        time.Duration
	delay           time.Duration
	pcmFrameBytes   int
	finished        bool
	err             error
}

const (
	matroskaTimestampScale = time.Millisecond
	matroskaClusterTicks   = 1000
	matroskaClusterBytes   = 256 << 10
	matroskaTrackUIDValue  = 1

	// A block header and track/time/flags use up to 8 bytes. A padded
	// BlockGroup adds up to 18 bytes for its header, padding and reference.
	matroskaBlockOverhead         = 26
	matroskaClusterTimestampBytes = 10
	// A cluster has a four-byte ID and size up to 3 bytes, including
	// a cluster containing a single maximum-size packet.
	matroskaClusterHeaderBytes = 7

	matroskaTimestamp       = 0xe7
	matroskaScale           = 0x2ad7b1
	matroskaDuration        = 0x4489
	matroskaMuxingApp       = 0x4d80
	matroskaWritingApp      = 0x5741
	matroskaFlagLacing      = 0x9c
	matroskaReferenceBlock  = 0xfb
	matroskaSeekPreRoll     = 0x56bb
	matroskaEBMLVersion     = 0x4286
	matroskaEBMLReadVersion = 0x42f7
	matroskaEBMLMaxID       = 0x42f2
	matroskaEBMLMaxSize     = 0x42f3
	matroskaDocVersion      = 0x4287
	matroskaDocReadVersion  = 0x4285
)

// NewMatroskaWriter validates the track and writes the initial container
// headers. A seekable destination gets a finite Segment size and Duration at
// Finish. A forward-only destination uses an unknown-size Segment.
func NewMatroskaWriter(
	out io.Writer, track MatroskaTrack, options MatroskaWriteOptions,
) (*MatroskaWriter, error) {
	if out == nil {
		return nil, errors.New("matroska: missing output")
	}
	if err := validateMatroskaWriteTrack(track, options.WebM); err != nil {
		return nil, err
	}
	metadata, err := matroskaWriteTags(options)
	if err != nil {
		return nil, err
	}
	docType := "matroska"
	if options.WebM {
		docType = "webm"
	}
	w := &MatroskaWriter{out: out, delay: track.CodecDelay}
	switch track.CodecID {
	case matroskaPCMLittle, matroskaPCMBig, matroskaPCMFloat:
		w.pcmFrameBytes = track.Channels * (track.BitDepth / 8)
	}
	if seeker, ok := out.(io.WriteSeeker); ok {
		if pos, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			if pos < 0 {
				return nil, audio.ErrEncodeSeekRequired
			}
			w.seeker, w.origin = seeker, pos
		}
	}
	// Assemble adjacent elements into the same buffers to avoid allocating
	// each scalar separately. Only the complete header is passed to Write.
	var fields [64]byte
	ebml := matroskaWriteUint(fields[:0], matroskaEBMLVersion, 1)
	ebml = matroskaWriteUint(ebml, matroskaEBMLReadVersion, 1)
	ebml = matroskaWriteUint(ebml, matroskaEBMLMaxID, 4)
	ebml = matroskaWriteUint(ebml, matroskaEBMLMaxSize, 8)
	ebml = matroskaWriteElement(ebml, matroskaDocType, []byte(docType))
	ebml = matroskaWriteUint(ebml, matroskaDocVersion, 4)
	ebml = matroskaWriteUint(ebml, matroskaDocReadVersion, 2)
	header := matroskaWriteElement(make([]byte, 0, 256+len(track.CodecPrivate)+len(metadata)), matroskaEBML, ebml)
	header = binary.BigEndian.AppendUint32(header, matroskaSegment)
	w.segmentSize = int64(len(header))
	header = binary.BigEndian.AppendUint64(header, (1<<57)-1) // Eight-byte unknown size.

	info := matroskaWriteUint(fields[:0], matroskaScale, uint64(matroskaTimestampScale))
	info = matroskaWriteElement(info, matroskaMuxingApp, []byte("BeatGlow Audio"))
	info = matroskaWriteElement(info, matroskaWritingApp, []byte("BeatGlow Audio"))
	if w.seeker != nil {
		// Duration is the last child of Info, with a fixed-width float body.
		info = matroskaWriteFloat(info, matroskaDuration, 0)
	}
	header = matroskaWriteElement(header, matroskaInfo, info)
	if w.seeker != nil {
		w.durationOffset = int64(len(header) - 8)
	}
	header = matroskaWriteTrack(header, track)
	header = append(header, metadata...)
	if len(header) > maxMatroskaHeader-12 {
		return nil, errPacketLimit
	}
	if err := w.write(header); err != nil {
		return nil, err
	}
	return w, nil
}

func validateMatroskaWriteTrack(t MatroskaTrack, webm bool) error {
	supported := false
	for _, id := range matroskaAudioCodecs() {
		if t.CodecID == id || id == matroskaAAC && strings.HasPrefix(t.CodecID, id+"/") {
			supported = true
			break
		}
	}
	if !supported || webm && t.CodecID != matroskaOpus && t.CodecID != matroskaVorbis {
		return fmt.Errorf("%w: unsupported audio mapping %q for the selected container", audio.ErrFormat, t.CodecID)
	}
	if len(t.CodecID) > 64 || t.SampleRate < 1 || t.SampleRate > math.MaxInt32 ||
		t.OutputSampleRate < 0 || t.OutputSampleRate > math.MaxInt32 ||
		t.Channels < 1 || t.Channels > 255 || t.BitDepth < 0 || t.BitDepth > 64 ||
		t.CodecDelay < 0 || t.SeekPreRoll < 0 || len(t.CodecPrivate) > maxMatroskaHeader {
		return fmt.Errorf("%w: invalid Matroska audio track", audio.ErrFormat)
	}
	switch t.CodecID {
	case matroskaPCMFloat, matroskaPCMLittle, matroskaPCMBig:
		if len(t.CodecPrivate) != 0 {
			return fmt.Errorf("%w: Matroska PCM has no CodecPrivate", audio.ErrFormat)
		}
		_, err := newMatroskaLosslessDecoder(matroskaPacketTrack{
			codecID: t.CodecID, rate: t.SampleRate, channels: t.Channels, bits: t.BitDepth,
		})
		if err != nil {
			return fmt.Errorf("%w: %v", audio.ErrFormat, err)
		}
	case matroskaOpus:
		if len(t.CodecPrivate) < 19 || string(t.CodecPrivate[:8]) != "OpusHead" {
			return fmt.Errorf("%w: invalid Matroska OpusHead", audio.ErrFormat)
		}
		preSkip := binary.LittleEndian.Uint16(t.CodecPrivate[10:12])
		rate := binary.LittleEndian.Uint32(t.CodecPrivate[12:16])
		delay := time.Duration(preSkip) * time.Second / 48000
		// OpusHead can leave the original input rate unspecified.
		if t.Channels != int(t.CodecPrivate[9]) || rate != 0 && uint32(t.SampleRate) != rate || t.CodecDelay != delay {
			return fmt.Errorf("%w: Matroska Opus track parameters disagree with OpusHead", audio.ErrFormat)
		}
	case matroskaVorbis, matroskaFLAC:
		if len(t.CodecPrivate) == 0 {
			return fmt.Errorf("%w: %s requires CodecPrivate", audio.ErrFormat, t.CodecID)
		}
	default:
		if strings.HasPrefix(t.CodecID, matroskaAAC) && len(t.CodecPrivate) == 0 {
			return fmt.Errorf("%w: %s requires CodecPrivate", audio.ErrFormat, t.CodecID)
		}
	}
	return nil
}

func matroskaWriteTrack(dst []byte, t MatroskaTrack) []byte {
	var entryFields [128]byte
	track := matroskaWriteUint(entryFields[:0], matroskaTrackNumber, matroskaTrackUIDValue)
	track = matroskaWriteUint(track, matroskaTrackUID, matroskaTrackUIDValue)
	track = matroskaWriteUint(track, matroskaTrackType, 2)
	track = matroskaWriteUint(track, matroskaFlagLacing, 0)
	track = matroskaWriteElement(track, matroskaCodecID, []byte(t.CodecID))
	if len(t.CodecPrivate) != 0 {
		track = matroskaWriteElement(track, matroskaCodecPrivate, t.CodecPrivate)
	}
	if t.CodecDelay != 0 || t.CodecID == matroskaOpus {
		track = matroskaWriteUint(track, matroskaCodecDelay, uint64(t.CodecDelay))
	}
	if t.SeekPreRoll != 0 {
		track = matroskaWriteUint(track, matroskaSeekPreRoll, uint64(t.SeekPreRoll))
	}
	var audioFields [32]byte
	params := matroskaWriteFloat(audioFields[:0], matroskaSamplingFrequency, float64(t.SampleRate))
	params = matroskaWriteUint(params, matroskaChannels, uint64(t.Channels))
	if t.OutputSampleRate != 0 {
		params = matroskaWriteFloat(params, matroskaOutputSamplingFrequency, float64(t.OutputSampleRate))
	}
	if t.BitDepth != 0 {
		params = matroskaWriteUint(params, matroskaBitDepth, uint64(t.BitDepth))
	}
	track = matroskaWriteElement(track, matroskaAudio, params)
	entrySize := 1 + matroskaSizeWidth(uint64(len(track))) + len(track)
	dst = matroskaWriteHeader(dst, matroskaTracks, entrySize)
	return matroskaWriteElement(dst, matroskaTrack, track)
}

// WritePacket appends one complete audio packet. Timestamps must be
// nonnegative and nondecreasing. Invalid packets leave the writer usable.
func (w *MatroskaWriter) WritePacket(packet MatroskaAudioPacket) error {
	if w.err != nil {
		return w.err
	}
	if w.finished {
		return io.ErrClosedPipe
	}
	if len(packet.Data) == 0 || len(packet.Data) > maxMatroskaPacket {
		return fmt.Errorf("%w: invalid Matroska packet size %d", audio.ErrFormat, len(packet.Data))
	}
	if w.pcmFrameBytes != 0 && len(packet.Data)%w.pcmFrameBytes != 0 {
		return fmt.Errorf("%w: Matroska PCM packet contains a partial sample frame", audio.ErrFormat)
	}
	if packet.Timestamp < w.lastTimestamp || packet.Duration < 0 ||
		packet.Duration > math.MaxInt64-packet.Timestamp ||
		packet.DiscardPadding < -packet.Duration || packet.DiscardPadding > packet.Duration {
		return fmt.Errorf("%w: invalid Matroska packet timing", audio.ErrFormat)
	}
	tick := int64(packet.Timestamp / matroskaTimestampScale)
	if packet.Timestamp%matroskaTimestampScale >= matroskaTimestampScale/2 {
		tick++
	}
	if tick-w.clusterTick > matroskaClusterTicks || len(w.cluster)+len(packet.Data) > matroskaClusterBytes+matroskaClusterHeaderBytes {
		if err := w.flushCluster(); err != nil {
			return err
		}
	}
	w.reserveCluster(len(packet.Data))
	if len(w.cluster) == 0 {
		w.startCluster(tick)
	}
	relative := uint16(tick - w.clusterTick)
	header := [4]byte{0x81, byte(relative >> 8), byte(relative), 0}
	if packet.DiscardPadding == 0 {
		if !packet.Dependent {
			header[3] = 0x80
		}
		w.cluster = matroskaAppendBlock(w.cluster, matroskaSimpleBlock, header[:], packet.Data)
	} else {
		var raw [8]byte
		binary.BigEndian.PutUint64(raw[:], uint64(packet.DiscardPadding))
		fields := matroskaWriteElement(nil, matroskaDiscardPadding, raw[:])
		if packet.Dependent {
			// RFC 9559 permits a self-reference when the dependencies are unknown.
			fields = matroskaWriteElement(fields, matroskaReferenceBlock, []byte{0})
		}
		blockSize := len(header) + len(packet.Data)
		groupSize := 1 + matroskaSizeWidth(uint64(blockSize)) + blockSize + len(fields)
		w.cluster = matroskaWriteHeader(w.cluster, matroskaBlockGroup, groupSize)
		w.cluster = matroskaAppendBlock(w.cluster, matroskaBlock, header[:], packet.Data)
		w.cluster = append(w.cluster, fields...)
	}
	w.lastTimestamp = packet.Timestamp
	end := packet.Timestamp + packet.Duration - max(0, packet.DiscardPadding)
	w.duration = max(w.duration, end-w.delay)
	return nil
}

// Finish flushes the stream. It may be called more than once.
func (w *MatroskaWriter) Finish() error {
	if w.err != nil || w.finished {
		return w.err
	}
	w.finished = true
	if w.cluster == nil {
		w.startCluster(0)
	}
	if err := w.flushCluster(); err != nil || w.seeker == nil {
		return err
	}
	end := w.origin + w.written
	size := w.written - w.segmentSize - 8
	if size >= (1<<56)-1 {
		w.err = errors.New("matroska: segment exceeds the EBML size limit")
		return w.err
	}
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], 1<<56|uint64(size))
	err := w.patch(w.segmentSize, raw[:])
	if err == nil {
		binary.BigEndian.PutUint64(raw[:], math.Float64bits(float64(w.duration)/float64(matroskaTimestampScale)))
		err = w.patch(w.durationOffset, raw[:])
	}
	w.err = errors.Join(err, w.seek(end))
	return w.err
}

// Reserve an entire packet at once. Large appends otherwise copy the cluster
// in the slice growth path several times before the first flush.
func (w *MatroskaWriter) reserveCluster(payload int) {
	needed := len(w.cluster) + payload + matroskaBlockOverhead
	if len(w.cluster) == 0 {
		needed += matroskaClusterHeaderBytes + matroskaClusterTimestampBytes
	}
	if needed <= cap(w.cluster) {
		return
	}
	capacity := min(max(1024, 2*cap(w.cluster)), matroskaClusterHeaderBytes+matroskaClusterBytes+matroskaBlockOverhead)
	w.cluster = append(make([]byte, 0, max(needed, capacity)), w.cluster...)
}

func (w *MatroskaWriter) startCluster(tick int64) {
	if w.cluster == nil {
		w.cluster = make([]byte, 0, matroskaClusterHeaderBytes+matroskaClusterTimestampBytes)
	}
	w.clusterTick = tick
	w.cluster = matroskaWriteUint(w.cluster[:matroskaClusterHeaderBytes], matroskaTimestamp, uint64(tick))
}

func (w *MatroskaWriter) flushCluster() error {
	if len(w.cluster) == 0 {
		return nil
	}
	// Fill the reserved header immediately before the body, so one Write
	// emits the entire cluster with the same minimal EBML size width.
	bodyLen := len(w.cluster) - matroskaClusterHeaderBytes
	start := matroskaClusterHeaderBytes - (4 + matroskaSizeWidth(uint64(bodyLen)))
	matroskaWriteHeader(w.cluster[start:start], matroskaCluster, bodyLen)
	err := w.write(w.cluster[start:])
	w.cluster = w.cluster[:0]
	return err
}

func (w *MatroskaWriter) write(data []byte) error {
	if int64(len(data)) > math.MaxInt64-w.origin-w.written {
		w.err = errors.New("matroska: output offset overflow")
		return w.err
	}
	w.err = matroskaWriteAll(w.out, data)
	if w.err == nil {
		w.written += int64(len(data))
	}
	return w.err
}

func (w *MatroskaWriter) patch(offset int64, data []byte) error {
	if err := w.seek(w.origin + offset); err != nil {
		return err
	}
	return matroskaWriteAll(w.out, data)
}

func (w *MatroskaWriter) seek(offset int64) error {
	pos, err := w.seeker.Seek(offset, io.SeekStart)
	if err == nil && pos != offset {
		return fmt.Errorf("matroska: seek to %d reached %d", offset, pos)
	}
	return err
}

func matroskaWriteAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// Block IDs occupy one byte and packet size limits cap the size VINT at three.
func matroskaAppendBlock(dst []byte, id byte, header, packet []byte) []byte {
	size := len(header) + len(packet)
	switch {
	case size < 0x7f:
		dst = append(dst, id, byte(0x80|size))
	case size < 0x3fff:
		dst = append(dst, id, byte(0x40|size>>8), byte(size))
	default:
		dst = append(dst, id, byte(0x20|size>>16), byte(size>>8), byte(size))
	}
	dst = append(dst, header...)
	return append(dst, packet...)
}

func matroskaWriteMaster(id uint32, children ...[]byte) []byte {
	size := 0
	for _, el := range children {
		size += len(el)
	}
	dst := matroskaWriteHeader(make([]byte, 0, size+12), id, size)
	for _, el := range children {
		dst = append(dst, el...)
	}
	return dst
}

func matroskaWriteUint(dst []byte, id uint32, value uint64) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], value)
	width := max(1, (bits.Len64(value)+7)/8)
	return matroskaWriteElement(dst, id, raw[len(raw)-width:])
}

func matroskaWriteFloat(dst []byte, id uint32, value float64) []byte {
	dst = matroskaWriteHeader(dst, id, 8)
	return binary.BigEndian.AppendUint64(dst, math.Float64bits(value))
}

func matroskaWriteElement(dst []byte, id uint32, payload []byte) []byte {
	return append(matroskaWriteHeader(dst, id, len(payload)), payload...)
}

func matroskaWriteHeader(dst []byte, id uint32, size int) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint32(raw[:4], id)
	idWidth := (bits.Len32(id) + 7) / 8
	dst = append(dst, raw[4-idWidth:4]...)
	width := matroskaSizeWidth(uint64(size))
	binary.BigEndian.PutUint64(raw[:], 1<<(7*width)|uint64(size))
	return append(dst, raw[8-width:]...)
}

func matroskaSizeWidth(size uint64) int {
	return (bits.Len64(size+1) + 6) / 7
}

var matroskaWriteTagNames = []struct {
	key  tag.Key
	name string
}{
	{tag.Title, matroskaTagTitle}, {tag.Artists, matroskaTagArtist},
	{tag.Album, matroskaTagAlbum}, {tag.AlbumArtists, matroskaTagAlbumArtist},
	{tag.Genres, matroskaTagGenre}, {tag.Date, matroskaTagReleaseDate},
	{tag.TrackNumber, matroskaTagTrackNumber}, {tag.DiscNumber, matroskaTagDiscNumber},
}

func matroskaWriteTags(options MatroskaWriteOptions) ([]byte, error) {
	metadata := options.Metadata
	if options.StrictMetadata {
		if len(metadata.Artwork()) != 0 {
			return nil, fmt.Errorf("%w: Matroska artwork", audio.ErrUnsupportedEncodeOption)
		}
		// Totals can come from position tags without a separate source field.
		if metadata.First(tag.TrackCount) != "" {
			return nil, fmt.Errorf("%w: Matroska metadata key TrackCount", audio.ErrUnsupportedEncodeOption)
		}
		if metadata.First(tag.DiscCount) != "" {
			return nil, fmt.Errorf("%w: Matroska metadata key DiscCount", audio.ErrUnsupportedEncodeOption)
		}
		for _, field := range metadata.SourceTags() {
			supported := false
			for _, name := range matroskaWriteTagNames {
				supported = supported || field.Key == name.key
			}
			if supported {
				continue
			}
			values := field.Values
			if field.Key != tag.Unknown {
				values = metadata.Values(field.Key)
			}
			for _, value := range values {
				if value != "" {
					return nil, fmt.Errorf("%w: Matroska metadata field %q in namespace %q",
						audio.ErrUnsupportedEncodeOption, field.Name, field.Namespace)
				}
			}
		}
	}
	var data []byte
	for _, field := range matroskaWriteTagNames {
		for _, value := range metadata.Values(field.key) {
			if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
				if options.StrictMetadata {
					return nil, fmt.Errorf("%w: invalid Matroska tag %s", audio.ErrUnsupportedEncodeOption, field.name)
				}
				continue
			}
			if len(value) > maxMatroskaTagText-len(data) {
				return nil, errPacketLimit
			}
			simple := matroskaWriteElement(nil, matroskaTagName, []byte(field.name))
			simple = matroskaWriteElement(simple, matroskaTagString, []byte(value))
			data = matroskaWriteElement(data, matroskaSimpleTag, simple)
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	target := matroskaWriteUint(nil, matroskaTargetType, matroskaTrackTarget)
	target = matroskaWriteUint(target, matroskaTagTrackUID, matroskaTrackUIDValue)
	entry := matroskaWriteMaster(matroskaTag, matroskaWriteElement(nil, matroskaTargets, target), data)
	return matroskaWriteElement(nil, matroskaTags, entry), nil
}
