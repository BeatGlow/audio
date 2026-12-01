package codec

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio/codec/aac/adts"
	apestream "github.com/BeatGlow/audio/codec/ape/bitstream"
	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	mp3stream "github.com/BeatGlow/audio/codec/mp3/bitstream"
	mp4container "github.com/BeatGlow/audio/codec/mp4"
	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/flac"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/internal/wma"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat struct {
	Codec        string
	SampleRateHz int
}

const (
	CodecAC3    = dolby.AC3CodecName  // Dolby Digital.
	CodecEAC3   = dolby.EAC3CodecName // Dolby Digital Plus.
	CodecTrueHD = truehd.CodecName    // Dolby TrueHD.
	CodecDSD    = dsd.CodecName       // Direct Stream Digital.

	CodecPCM   = wave.PCMCodecName   // Uncompressed pulse-code modulation.
	CodecALaw  = wave.ALawCodecName  // G.711 A-law.
	CodecMuLaw = wave.MuLawCodecName // G.711 mu-law.
	CodecIMA4  = aiff.IMA4CodecName  // Apple IMA 4:1 ADPCM.

	CodecWMA = wma.CodecName // Windows Media Audio.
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
		return flacstream.Identifier
	case audioFileAPE:
		return apestream.Identifier
	case audioFileWAV:
		return "WAVE"
	case audioFileAIFF:
		return "AIFF"
	case audioFileAIFC:
		return "AIFC"
	case audioFileMP3:
		return mp3stream.Identifier
	case audioFileADTS:
		return "ADTS/AAC"
	case audioFileMP4:
		if h.format.Codec != "" {
			return "MP4/" + h.format.Codec
		}
		return "MP4"
	case audioFileMatroska:
		return matroskastream.Format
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
		var limit int64
		if _, streaming := file.(*sourceFormatPrefix); streaming {
			limit = maxSourceFormatPrefix
		}
		codec, rate := matroskastream.Inspect(file, size, limit)
		return sourceFormat(codec, rate)
	case audioFileASF:
		info, err := readASFHeader(file, size, false)
		if err == nil && len(info.config) >= 8 {
			return sourceFormat(CodecWMA, int(binary.LittleEndian.Uint32(info.config[4:])))
		}
		return SourceFormat{}
	case audioFileOgg:
		codecID, rate := oggdecode.Inspect(io.NewSectionReader(file, 0, min(size, maxSourceFormatPrefix)))
		return sourceFormat(codecID, rate)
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
		var wavPack [dsd.WavPackHeaderSize]byte
		if _, err := file.ReadAt(wavPack[:], 0); err == nil && dsd.IsWavPackDSD(wavPack[:]) {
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
	case apestream.MatchPrefix(header[:]):
		return inspectAPE(file, size, 0), nil
	case string(header[:4]) == flac.Signature:
		result := audioFileHeader{kind: audioFileFLAC}
		info, err := flac.ReadStreamHeader(io.NewSectionReader(file, 0, size))
		if err == nil && info.MinBlockSize >= 16 && info.MaxBlockSize >= 16 {
			result.format = sourceFormat(flacstream.Identifier, info.SampleRate)
		}
		return result, nil
	case string(header[:4]) == ogg.Signature:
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

	if string(header[:len(matroskastream.Signature)]) == matroskastream.Signature {
		// The decoder validates the document type and selects its audio track.
		return audioFileHeader{kind: audioFileMatroska}, nil
	}
	kind := audioFileUnknown
	if mp4.Sniff(header[:]) {
		// The metadata probe scans a bounded run of boxes. The decoder
		// checks the actual track codec, including in fragmented files.
		kind = audioFileMP4
		if codecID, rate, trackOffset := mp4container.Inspect(file, size); codecID != "" {
			return audioFileHeader{
				kind:        kind,
				format:      sourceFormat(codecID, rate),
				trackOffset: trackOffset,
			}, nil
		}
	}
	offset := int64(0)
	if string(header[:3]) == "ID3" {
		var ok bool
		if apeOffset, found := apestream.PayloadAfterID3(file, size); found {
			return inspectAPE(file, size, apeOffset), nil
		}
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
			format: sourceFormat(mp3stream.Identifier, rate),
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

func inspectWAV(file io.ReaderAt, size int64) SourceFormat {
	var format [40]byte
	n := wave.ReadChunk(file, size, "fmt ", binary.LittleEndian, format[:])
	return sourceFormat(CodecPCM, wave.SampleRateFromFormat(format[:n]))
}

func inspectAIFF(file io.ReaderAt, size int64, compressed bool) SourceFormat {
	name, rate := aiff.Inspect(file, size, compressed)
	return sourceFormat(name, rate)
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
		return sourceFormat(adts.Identifier, rate)
	}
	if remaining < adts.HeaderSize {
		return SourceFormat{}
	}
	if _, err := file.ReadAt(header[:], offset+int64(length)); err != nil {
		return SourceFormat{}
	}
	if nextRate, _ := adtsFrame(header[:]); rate == nextRate {
		return sourceFormat(adts.Identifier, rate)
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

func inspectAPE(file io.ReaderAt, size, offset int64) audioFileHeader {
	if offset != 0 {
		file = io.NewSectionReader(file, offset, size-offset)
	}
	return audioFileHeader{
		kind: audioFileAPE, offset: offset,
		format: SourceFormat{Codec: apestream.Identifier, SampleRateHz: apestream.SampleRate(file)},
	}
}
