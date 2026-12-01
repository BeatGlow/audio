package codec

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio/codec/aac/adts"
	apeBitstream "github.com/BeatGlow/audio/codec/ape/bitstream"
	dsdBitstream "github.com/BeatGlow/audio/codec/dsd/bitstream"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	matroskaBitstream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	mp3Header "github.com/BeatGlow/audio/codec/mp3/header"
	mp4container "github.com/BeatGlow/audio/codec/mp4"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/codec/ogg/inspect"
	"github.com/BeatGlow/audio/codec/wma/asf"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat struct {
	Codec        string
	SampleRateHz int
}

const (
	CodecPCM   = iffchunks.PCMCodecName   // Uncompressed pulse-code modulation.
	CodecALaw  = iffchunks.ALawCodecName  // G.711 A-law.
	CodecMuLaw = iffchunks.MuLawCodecName // G.711 mu-law.
	CodecIMA4  = aiff.IMA4CodecName       // Apple IMA 4:1 ADPCM.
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
		return flacHeader.Identifier
	case audioFileAPE:
		return apeBitstream.Identifier
	case audioFileWAV:
		return "WAVE"
	case audioFileAIFF:
		return "AIFF"
	case audioFileAIFC:
		return "AIFC"
	case audioFileMP3:
		return mp3Header.Identifier
	case audioFileADTS:
		return "ADTS/AAC"
	case audioFileMP4:
		if h.format.Codec != "" {
			return "MP4/" + h.format.Codec
		}
		return "MP4"
	case audioFileMatroska:
		return matroskaBitstream.Format
	case audioFileOgg:
		return "Ogg"
	case audioFileASF:
		return asf.FormatName
	case audioFileDSF:
		return dsdBitstream.Format
	case audioFileDFF:
		return dsdBitstream.DSDIFFFormat
	case audioFileWavPackDSD:
		return dsdBitstream.WavPackFormat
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
		codec, rate := matroskaBitstream.Inspect(file, size, limit)
		return sourceFormat(codec, rate)
	case audioFileASF:
		return sourceFormat(asf.Identifier, asf.SampleRate(file, size))
	case audioFileOgg:
		codecID, rate := inspect.Inspect(io.NewSectionReader(file, 0, min(size, maxSourceFormatPrefix)))
		return sourceFormat(codecID, rate)
	}
	return header.format
}

// detectAudioFile identifies the container and any supported codec from its
// bytes. The public probe reads Matroska and Ogg track metadata separately.
func detectAudioFile(file io.ReaderAt, size int64) (audioFileHeader, error) {
	var filePrefix [12]byte
	if size < int64(len(filePrefix)) {
		return audioFileHeader{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(filePrefix[:], 0); err != nil {
		return audioFileHeader{}, err
	}
	if string(filePrefix[:]) == asf.Signature[:len(filePrefix)] && size >= int64(len(asf.Signature)) {
		var tail [len(asf.Signature) - len(filePrefix)]byte
		if n, err := file.ReadAt(tail[:], int64(len(filePrefix))); n != len(tail) {
			if err == nil || err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return audioFileHeader{}, err
		}
		if string(tail[:]) == asf.Signature[len(filePrefix):] {
			return audioFileHeader{kind: audioFileASF}, nil
		}
	}

	var kindDSD audioFileFormat
	switch string(filePrefix[:4]) {
	case "wvpk":
		var wavPack [dsd.WavPackHeaderSize]byte
		if _, err := file.ReadAt(wavPack[:], 0); err == nil && dsd.IsWavPackDSD(wavPack[:]) {
			result := audioFileHeader{kind: audioFileWavPackDSD}
			if rate := dsdBitstream.WavPackSampleRate(file, wavPack[:], size); rate != 0 {
				result.format = SourceFormat{Codec: dsdBitstream.Identifier, SampleRateHz: rate}
			}
			return result, nil
		}
	case dsdBitstream.DSFSignature:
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
		if rate := dsdBitstream.SampleRate(file, math.MaxInt64, result.formatName()); rate != 0 {
			result.format = SourceFormat{Codec: dsdBitstream.Identifier, SampleRateHz: rate}
		}
		return result, nil
	}
	switch {
	case apeBitstream.MatchPrefix(filePrefix[:]):
		return inspectAPE(file, size, 0), nil
	case string(filePrefix[:4]) == flacHeader.Signature:
		result := audioFileHeader{kind: audioFileFLAC}
		info, err := flacHeader.ReadStreamHeader(io.NewSectionReader(file, 0, size))
		if err == nil && info.MinBlockSize >= 16 && info.MaxBlockSize >= 16 {
			result.format = sourceFormat(flacHeader.Identifier, info.SampleRate)
		}
		return result, nil
	case string(filePrefix[:4]) == ogg.Signature:
		return audioFileHeader{kind: audioFileOgg}, nil
	case iffchunks.Sniff(filePrefix[:]):
		return audioFileHeader{
			kind:   audioFileWAV,
			format: inspectWAV(file, size),
		}, nil
	case string(filePrefix[:4]) == "FORM" && string(filePrefix[8:]) == "AIFF":
		return audioFileHeader{
			kind:   audioFileAIFF,
			format: inspectAIFF(file, size, false),
		}, nil
	case string(filePrefix[:4]) == "FORM" && string(filePrefix[8:]) == "AIFC":
		return audioFileHeader{
			kind:   audioFileAIFC,
			format: inspectAIFF(file, size, true),
		}, nil
	}

	if binary.BigEndian.Uint16(filePrefix[:]) == truehd.TimestampSync && size >= truehd.StreamPrefixSize {
		var prefix [truehd.StreamPrefixSize]byte
		if _, err := file.ReadAt(prefix[:], 0); err != nil {
			return audioFileHeader{}, err
		}
		if dolby := dolbyStreamHeader(prefix[:]); dolby.kind != audioFileUnknown {
			return dolby, nil
		}
	}
	if dolby := dolbyStreamHeader(filePrefix[:]); dolby.kind != audioFileUnknown {
		return dolby, nil
	}

	if string(filePrefix[:len(matroskaBitstream.Signature)]) == matroskaBitstream.Signature {
		// The decoder validates the document type and selects its audio track.
		return audioFileHeader{kind: audioFileMatroska}, nil
	}
	kind := audioFileUnknown
	if mp4.Sniff(filePrefix[:]) {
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
	if string(filePrefix[:3]) == "ID3" {
		var ok bool
		if apeOffset, found := apeBitstream.PayloadAfterID3(file, size); found {
			return inspectAPE(file, size, apeOffset), nil
		}
		offset, ok = wire.LeadingSize(filePrefix[:])
		if !ok {
			return audioFileHeader{}, nil
		}
	}
	rate, _ := mp3Header.Probe(file, size, offset)
	if rate == 0 {
		if format := inspectADTS(file, size, offset); format.Codec != "" {
			return audioFileHeader{
				kind:   audioFileADTS,
				format: format,
				offset: offset,
			}, nil
		}
		if offset != 0 {
			_, rate, _ = mp3Header.ProbeAfterID3(file, size, offset)
		}
	}
	if rate != 0 {
		return audioFileHeader{
			kind:   audioFileMP3,
			format: sourceFormat(mp3Header.Identifier, rate),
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
	n := iffchunks.ReadChunk(file, size, "fmt ", binary.LittleEndian, format[:])
	return sourceFormat(CodecPCM, iffchunks.SampleRateFromFormat(format[:n]))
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
		format: SourceFormat{Codec: apeBitstream.Identifier, SampleRateHz: apeBitstream.SampleRate(file)},
	}
}
