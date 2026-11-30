package codec

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/heaac/adts"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat struct {
	Codec        string
	SampleRateHz int
}

const (
	CodecAC3    = "AC-3"   // Dolby Digital.
	CodecEAC3   = "E-AC-3" // Dolby Digital Plus.
	CodecTrueHD = "TrueHD" // Dolby TrueHD.
	CodecDSD    = "DSD"    // Direct Stream Digital.
	CodecFLAC   = "FLAC"   // Free Lossless Audio Codec.
	CodecPCM    = "PCM"    // Uncompressed pulse-code modulation.
	CodecALaw   = "A-law"  // G.711 A-law.
	CodecMuLaw  = "mu-law" // G.711 mu-law.
	CodecIMA4   = "IMA4"   // Apple IMA 4:1 ADPCM.
	CodecMP3    = "MP3"    // MPEG Audio Layer III.
	CodecAAC    = "AAC"    // Advanced Audio Coding.
	CodecAPE    = "APE"    // Monkey's Audio.
	CodecALAC   = "ALAC"   // Apple Lossless Audio Codec.
	CodecOpus   = "Opus"   // Opus audio.
	CodecVorbis = "Vorbis" // Vorbis audio.
	CodecWMA    = "WMA"    // Windows Media Audio.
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
	audioFileOgg
	audioFileAC3
	audioFileEAC3
	audioFileTrueHD
	audioFileASF
	audioFileDSF
	audioFileDFF
	audioFileWavPackDSD
	audioFileAPE
)

type audioFileHeader struct {
	kind        audioFileFormat
	format      SourceFormat
	offset      int64 // Audio frame offset after a leading tag or timestamp.
	trackOffset int64 // Selected MP4 track box offset, when known.
}

func (h audioFileHeader) formatName() string {
	switch h.kind {
	case audioFileAC3, audioFileEAC3, audioFileTrueHD:
		return h.format.Codec
	case audioFileFLAC:
		return CodecFLAC
	case audioFileAPE:
		return CodecAPE
	case audioFileWAV:
		return "WAVE"
	case audioFileAIFF:
		return "AIFF"
	case audioFileAIFC:
		return "AIFC"
	case audioFileMP3:
		return CodecMP3
	case audioFileADTS:
		return "ADTS/AAC"
	case audioFileMP4:
		if h.format.Codec != "" {
			return "MP4/" + h.format.Codec
		}
		return "MP4"
	case audioFileMatroska:
		return "Matroska"
	case audioFileOgg:
		return "Ogg"
	case audioFileASF:
		return wmaASFFormat
	case audioFileDSF:
		return "DSF"
	case audioFileDFF:
		return "DSDIFF"
	case audioFileWavPackDSD:
		return "WavPack DSD"
	default:
		return ""
	}
}

// ReadSourceFormat reads the encoded codec and rate from r's current
// position. It leaves r open and restores the position of seekable inputs.
// A nonseekable input may be consumed by up to 64 KiB. Unrecognized or
// unreadable headers return a zero SourceFormat. No decoder imports are
// needed for this header inspection.
//
// For Matroska and WebM, the probe uses track metadata before the first
// cluster. It reports the preferred supported audio track's SamplingFrequency
// field, with the Matroska default when omitted. OutputSamplingFrequency and
// the sample rate of decoded PCM can differ.
func ReadSourceFormat(r io.Reader) SourceFormat {
	if r == nil {
		return SourceFormat{}
	}
	rs, ok := r.(io.ReadSeeker)
	if !ok {
		return inspectAudioHeader(&sourceFormatPrefix{reader: r}, maxSourceFormatPrefix)
	}
	start, err := rs.Seek(0, io.SeekCurrent)
	if err != nil {
		// Pipes may expose Seek but fail it with ESPIPE.
		return inspectAudioHeader(&sourceFormatPrefix{reader: r}, maxSourceFormatPrefix)
	}
	defer func() { _, _ = rs.Seek(start, io.SeekStart) }()
	end, err := rs.Seek(0, io.SeekEnd)
	if err != nil || start < 0 || end < start {
		return SourceFormat{}
	}
	reader, ok := rs.(io.ReaderAt)
	if !ok {
		reader = seekerAt{rs}
	}
	section := io.NewSectionReader(reader, start, end-start)
	return inspectAudioHeader(section, section.Size())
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
	switch header.kind {
	case audioFileAC3, audioFileEAC3, audioFileTrueHD:
		return inspectDolbyStream(file, header)
	case audioFileMatroska:
		return inspectMatroskaAudio(file, size)
	case audioFileASF:
		info, err := readASFHeader(file, size, false)
		if err == nil && len(info.config) >= 8 {
			return sourceFormat(CodecWMA, int(binary.LittleEndian.Uint32(info.config[4:])))
		}
		return SourceFormat{}
	case audioFileOgg:
		packets := oggPackets{source: io.NewSectionReader(file, 0, min(size, maxSourceFormatPrefix))}
		format, _ := packets.selectAudio(nil)
		return format
	}
	return header.format
}

// detectAudioFile identifies the container and any supported codec from its
// bytes. The public probe reads Matroska and Ogg track metadata separately.
func detectAudioFile(file io.ReaderAt, size int64) (audioFileHeader, error) {
	var header [12]byte
	if size < int64(len(header)) {
		return audioFileHeader{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return audioFileHeader{}, err
	}
	if string(header[:]) == asfHeaderGUID[:len(header)] && size >= int64(len(asfHeaderGUID)) {
		var tail [len(asfHeaderGUID) - len(header)]byte
		if err := asfReadAt(file, tail[:], int64(len(header))); err != nil {
			return audioFileHeader{}, err
		}
		if string(tail[:]) == asfHeaderGUID[len(header):] {
			return audioFileHeader{kind: audioFileASF}, nil
		}
	}

	var kindDSD audioFileFormat
	switch string(header[:4]) {
	case "wvpk":
		var wavPack [wavPackHeaderSize]byte
		if _, err := file.ReadAt(wavPack[:], 0); err == nil && isWavPackDSD(wavPack[:]) {
			return audioFileHeader{
				kind:   audioFileWavPackDSD,
				format: inspectWavPackDSD(file, wavPack[:], size),
			}, nil
		}
	case "DSD ":
		kindDSD = audioFileDSF
	case "FRM8":
		var form [4]byte
		if _, err := file.ReadAt(form[:], 12); err == nil && string(form[:]) == "DSD " {
			kindDSD = audioFileDFF
		}
	}
	if kindDSD != audioFileUnknown {
		result := audioFileHeader{kind: kindDSD}
		// Inspect the format without requiring the bounded probe to contain audio.
		if dsd, err := readDSDHeader(file, math.MaxInt64, kindDSD); err == nil {
			result.format = SourceFormat{Codec: CodecDSD, SampleRateHz: dsd.rate}
		}
		return result, nil
	}
	switch {
	case string(header[:4]) == apeMagic:
		result := audioFileHeader{kind: audioFileAPE, format: SourceFormat{Codec: CodecAPE}}
		if info, err := readAPEHeader(file, math.MaxInt64); err == nil {
			result.format.SampleRateHz = info.rate
		}
		return result, nil
	case string(header[:4]) == flac.Signature:
		result := audioFileHeader{kind: audioFileFLAC}
		info, err := flac.ReadStreamHeader(io.NewSectionReader(file, 0, size))
		if err == nil && info.MinBlockSize >= 16 && info.MaxBlockSize >= 16 {
			result.format = sourceFormat(CodecFLAC, info.SampleRate)
		}
		return result, nil
	case string(header[:4]) == oggSignature:
		return audioFileHeader{kind: audioFileOgg}, nil
	case wave.Sniff(header[:]):
		return audioFileHeader{
			kind:   audioFileWAV,
			format: inspectWAV(file, size),
		}, nil
	case string(header[:4]) == "FORM" && string(header[8:]) == "AIFF":
		return audioFileHeader{
			kind:   audioFileAIFF,
			format: inspectAIFF(file, size, false),
		}, nil
	case string(header[:4]) == "FORM" && string(header[8:]) == "AIFC":
		return audioFileHeader{
			kind:   audioFileAIFC,
			format: inspectAIFF(file, size, true),
		}, nil
	}

	if binary.BigEndian.Uint16(header[:]) == trueHDTimestampSync && size >= trueHDPrefixSize {
		var prefix [trueHDPrefixSize]byte
		if _, err := file.ReadAt(prefix[:], 0); err != nil {
			return audioFileHeader{}, err
		}
		if dolby := dolbyStreamHeader(prefix[:]); dolby.kind != audioFileUnknown {
			return dolby, nil
		}
	}
	if dolby := dolbyStreamHeader(header[:]); dolby.kind != audioFileUnknown {
		return dolby, nil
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
		if format, trackOffset := inspectMP4Audio(file, size); format.Codec != "" {
			return audioFileHeader{
				kind:        kind,
				format:      format,
				trackOffset: trackOffset,
			}, nil
		}
	}
	offset := int64(0)
	if string(header[:3]) == "ID3" {
		var ok bool
		offset, ok = mp3.LeadingID3v2Size(header[:])
		if !ok {
			return audioFileHeader{}, nil
		}
	}
	rate, _ := mp3.Probe(file, size, offset)
	if rate == 0 {
		if format := inspectADTS(file, size, offset); format.Codec != "" {
			return audioFileHeader{
				kind:   audioFileADTS,
				format: format,
				offset: offset,
			}, nil
		}
		if offset != 0 {
			_, rate, _ = mp3.ProbeAfterID3(file, size, offset)
		}
	}
	if rate != 0 {
		return audioFileHeader{
			kind:   audioFileMP3,
			format: sourceFormat(CodecMP3, rate),
		}, nil
	}
	return audioFileHeader{kind: kind}, nil
}

func sourceFormat(codec string, rate int) SourceFormat {
	if rate > 0 && rate <= 1_048_575 {
		return SourceFormat{
			Codec:        codec,
			SampleRateHz: rate,
		}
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
	if n < 18 || compressed && n < len(common) {
		return SourceFormat{}
	}
	var compression string
	if compressed {
		compression = string(common[18:])
	}
	pcm, ok := aiffSampleEncoding(compression, int(binary.BigEndian.Uint16(common[6:])))
	if !ok {
		return SourceFormat{}
	}
	return sourceFormat(pcm.codec, aiffSampleRate(common[:]))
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
