package audio

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	"github.com/Eyevinn/mp4ff/aac"
	"github.com/arabian9ts/aac-go/adts"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/flac"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat struct {
	Codec        string
	SampleRateHz int
}

const (
	// CodecFLAC is Free Lossless Audio Codec.
	CodecFLAC = "FLAC"
	// CodecPCM is uncompressed pulse-code modulation.
	CodecPCM = "PCM"
	// CodecMP3 is MPEG Audio Layer III.
	CodecMP3 = "MP3"
	// CodecAAC is Advanced Audio Coding.
	CodecAAC = "AAC"
	// CodecALAC is the Apple Lossless Audio Codec.
	CodecALAC = "ALAC"
)

type audioFileFormat uint8

const (
	audioFileUnknown audioFileFormat = iota
	audioFileFLAC
	audioFileWAV
	audioFileAIFF
	audioFileAIFC
	audioFileMP3
	audioFileADTS
	audioFileMP4
	audioFileMatroska
)

type audioFileHeader struct {
	kind   audioFileFormat
	format SourceFormat
	offset int64 // Audio frame offset for ADTS with a leading tag.
}

// ReadSourceFormat reads audio headers without decoding samples or closing r.
// For seekable readers it inspects from offset zero and restores the original
// position. For other readers it consumes up to 64 KiB from the current
// position. Callers that need to replay that prefix should supply an
// independently buffered view. Unrecognized or unreadable inputs return a
// zero SourceFormat.
func ReadSourceFormat(r io.Reader) SourceFormat {
	if r == nil {
		return SourceFormat{}
	}
	rs, ok := r.(io.ReadSeeker)
	if !ok {
		return inspectAudioHeader(&sourceFormatPrefix{reader: r}, maxSourceFormatPrefix)
	}
	offset, err := rs.Seek(0, io.SeekCurrent)
	if err != nil {
		// Pipes may expose Seek but fail it with ESPIPE.
		return inspectAudioHeader(&sourceFormatPrefix{reader: r}, maxSourceFormatPrefix)
	}
	defer func() { _, _ = rs.Seek(offset, io.SeekStart) }()
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return SourceFormat{}
	}
	reader, ok := rs.(io.ReaderAt)
	if !ok {
		reader = seekerAt{rs}
	}
	return inspectAudioHeader(reader, size)
}

const maxSourceFormatPrefix = 64 << 10

type sourceFormatPrefix struct {
	reader io.Reader
	data   []byte
}

func (p *sourceFormatPrefix) ReadAt(dst []byte, offset int64) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if offset < 0 || offset > maxSourceFormatPrefix-int64(len(dst)) {
		return 0, io.EOF
	}
	end := int(offset) + len(dst)
	if len(p.data) < end {
		start := len(p.data)
		p.data = append(p.data, make([]byte, end-start)...)
		n, err := io.ReadFull(p.reader, p.data[start:])
		p.data = p.data[:start+n]
		if err != nil && len(p.data) <= int(offset) {
			return 0, err
		}
	}
	n := copy(dst, p.data[offset:])
	if n != len(dst) {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

type seekerAt struct{ io.ReadSeeker }

func (s seekerAt) ReadAt(dst []byte, offset int64) (int, error) {
	if _, err := s.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(s.ReadSeeker, dst)
}

func inspectAudioHeader(file io.ReaderAt, size int64) SourceFormat {
	header, _ := detectAudioFile(file, size)
	return header.format
}

// detectAudioFile identifies the container and any supported codec from its
// bytes. Waveform decoding and the now-playing format probe use the same rules.
func detectAudioFile(file io.ReaderAt, size int64) (audioFileHeader, error) {
	var header [12]byte
	if size < int64(len(header)) {
		return audioFileHeader{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return audioFileHeader{}, err
	}
	switch {
	case string(header[:4]) == flac.Signature:
		result := audioFileHeader{kind: audioFileFLAC}
		// STREAMINFO must be the first block and has a fixed 34-byte payload.
		if header[4]&0x7f != 0 || !bytes.Equal(header[5:8], []byte{0, 0, 34}) {
			return result, nil
		}
		block, err := meta.Parse(io.NewSectionReader(file, 4, 38))
		if err == nil {
			if info, ok := block.Body.(*meta.StreamInfo); ok {
				result.format = sourceFormat(CodecFLAC, int(info.SampleRate))
			}
		}
		return result, nil
	case wave.Sniff(header[:]):
		return audioFileHeader{kind: audioFileWAV, format: inspectWAV(file, size)}, nil
	case string(header[:4]) == "FORM" && string(header[8:]) == "AIFF":
		return audioFileHeader{kind: audioFileAIFF, format: inspectAIFF(file, size, false)}, nil
	case string(header[:4]) == "FORM" && string(header[8:]) == "AIFC":
		return audioFileHeader{kind: audioFileAIFC, format: inspectAIFF(file, size, true)}, nil
	}

	if binary.BigEndian.Uint32(header[:4]) == matroskaEBML {
		// The decoder validates the document type and selects its audio track.
		return audioFileHeader{kind: audioFileMatroska}, nil
	}
	kind := audioFileUnknown
	if mp4.Sniff(header[:]) {
		// The metadata probe scans a bounded run of boxes. The decoder
		// checks the actual track codec, including in fragmented files.
		kind = audioFileMP4
		if format := inspectMP4Audio(file, size); format.Codec != "" {
			return audioFileHeader{kind: kind, format: format}, nil
		}
	}
	offset := int64(0)
	if string(header[:3]) == "ID3" {
		var ok bool
		offset, ok = mp3.ID3v2Size(header[:])
		if !ok {
			return audioFileHeader{}, nil
		}
	}
	if rate, _ := mp3.Probe(file, size, offset); rate != 0 {
		return audioFileHeader{kind: audioFileMP3, format: sourceFormat(CodecMP3, rate)}, nil
	}
	if format := inspectADTS(file, size, offset); format.Codec != "" {
		return audioFileHeader{kind: audioFileADTS, format: format, offset: offset}, nil
	}
	return audioFileHeader{kind: kind}, nil
}

func sourceFormat(codec string, rate int) SourceFormat {
	if rate > 0 && rate <= 1_048_575 {
		return SourceFormat{Codec: codec, SampleRateHz: rate}
	}
	return SourceFormat{}
}

// mediaChunk scans bounded RIFF or FORM headers without reading skipped payloads.
func mediaChunk(file io.ReaderAt, size int64, name string, order binary.ByteOrder, buf []byte) int {
	offset, length := mediaChunkBounds(file, size, name, order)
	if length == 0 {
		return 0
	}
	n, _ := file.ReadAt(buf[:min(int64(len(buf)), length)], offset)
	return n
}

func mediaChunkBounds(file io.ReaderAt, size int64, name string, order binary.ByteOrder) (int64, int64) {
	var header [8]byte
	for offset, scanned := int64(12), 0; offset <= size-8 && scanned < 64; scanned++ {
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return 0, 0
		}
		offset += 8
		length := int64(order.Uint32(header[4:]))
		if length > size-offset {
			return 0, 0
		}
		if string(header[:4]) == name {
			return offset, length
		}
		offset += length + length%2
	}
	return 0, 0
}

func inspectWAV(file io.ReaderAt, size int64) SourceFormat {
	var format [40]byte
	n := mediaChunk(file, size, "fmt ", binary.LittleEndian, format[:])
	return sourceFormat(CodecPCM, wave.SampleRateFromFormat(format[:n]))
}

func inspectAIFF(file io.ReaderAt, size int64, compressed bool) SourceFormat {
	var common [22]byte
	n := mediaChunk(file, size, "COMM", binary.BigEndian, common[:])
	if n < 18 {
		return SourceFormat{}
	}
	if compressed {
		if n < len(common) {
			return SourceFormat{}
		}
		if _, _, ok := aifcPCMEncoding(string(common[18:])); !ok {
			return SourceFormat{}
		}
	}
	exponent := int(binary.BigEndian.Uint16(common[8:10]))
	if exponent < 16_383 || exponent > 16_402 {
		return SourceFormat{}
	}
	rate := math.Ldexp(float64(binary.BigEndian.Uint64(common[10:18])), exponent-16_383-63)
	return sourceFormat(CodecPCM, int(rate))
}

func aifcPCMEncoding(compression string) (order binary.ByteOrder, floatBits int, ok bool) {
	switch compression {
	case "NONE", "twos":
		return binary.BigEndian, 0, true
	case "sowt":
		return binary.LittleEndian, 0, true
	case "fl32", "FL32":
		return binary.BigEndian, 32, true
	case "fl64", "FL64":
		return binary.BigEndian, 64, true
	default:
		return nil, 0, false
	}
}

func inspectADTS(file io.ReaderAt, size, offset int64) SourceFormat {
	var header [adts.HeaderSize]byte
	if offset > size-adts.HeaderSize {
		return SourceFormat{}
	}
	if _, err := file.ReadAt(header[:], offset); err != nil {
		return SourceFormat{}
	}
	rate, length := adtsFrame(header[:])
	if rate == 0 || length == 0 {
		return SourceFormat{}
	}
	remaining := size - offset - int64(length)
	if remaining == 0 {
		return sourceFormat(CodecAAC, rate)
	}
	if remaining < adts.HeaderSize {
		return SourceFormat{}
	}
	if _, err := file.ReadAt(header[:], offset+int64(length)); err != nil {
		return SourceFormat{}
	}
	if nextRate, _ := adtsFrame(header[:]); rate == nextRate {
		return sourceFormat(CodecAAC, rate)
	}
	return SourceFormat{}
}

func adtsFrame(header []byte) (int, int) {
	frame, err := adts.Parse(header)
	if err != nil || frame.FrameLength == frame.PayloadOffset() {
		return 0, 0
	}
	return aac.FrequencyTable[frame.SamplingFrequencyIndex], frame.FrameLength
}
