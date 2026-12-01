package audio

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/BeatGlow/audio/codec/aac/adts"
	aiffHeader "github.com/BeatGlow/audio/codec/aiff/header"
	apeHeader "github.com/BeatGlow/audio/codec/ape/header"
	dsdHeader "github.com/BeatGlow/audio/codec/dsd/header"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
	mp3Header "github.com/BeatGlow/audio/codec/mp3/header"
	"github.com/BeatGlow/audio/codec/mp4"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/codec/ogg/inspect"
	truehdHeader "github.com/BeatGlow/audio/codec/truehd/header"
	waveHeader "github.com/BeatGlow/audio/codec/wave/header"
	"github.com/BeatGlow/audio/codec/wma/asf"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

type sourceFormatHeader struct {
	codec        string
	sampleRateHz int
}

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
	format      sourceFormatHeader
	offset      int64 // Audio frame offset after a leading tag or timestamp.
	trackOffset int64 // Selected MP4 track box offset, when known.
}

func (h audioFileHeader) formatName() string {
	switch h.kind {
	case audioFileAC3, audioFileEAC3, audioFileTrueHD:
		return h.format.codec
	case audioFileFLAC:
		return flacHeader.Identifier
	case audioFileAPE:
		return apeHeader.Identifier
	case audioFileWAV:
		return waveHeader.Format
	case audioFileAIFF:
		return aiffHeader.Format
	case audioFileAIFC:
		return aiffHeader.AIFCFormat
	case audioFileMP3:
		return mp3Header.Identifier
	case audioFileADTS:
		return adts.Format + "/" + adts.Identifier
	case audioFileMP4:
		if h.format.codec != "" {
			return mp4.Format + "/" + h.format.codec
		}
		return mp4.Format
	case audioFileMatroska:
		return ebml.Format
	case audioFileOgg:
		return ogg.Format
	case audioFileASF:
		return asf.FormatName
	case audioFileDSF:
		return dsdHeader.Format
	case audioFileDFF:
		return dsdHeader.DSDIFFFormat
	case audioFileWavPackDSD:
		return dsdHeader.WavPackFormat
	default:
		return ""
	}
}

// ReadSourceFormat reads the encoded codec and rate from r's current
// position. It leaves r open and restores the position of seekable inputs.
// A nonseekable input may be consumed by up to 64 KiB. Unrecognized or
// unreadable headers return an empty codec name and a zero sample rate.
// Header inspection works without registering decoders.
//
// For Matroska and WebM, the probe uses track metadata before the first
// cluster. It reports the preferred supported audio track's SamplingFrequency
// field, with the Matroska default when omitted. OutputSamplingFrequency and
// the sample rate of decoded PCM can differ.
func ReadSourceFormat(r io.Reader) (codec string, sampleRateHz int) {
	format := readSourceFormat(r)
	return format.codec, format.sampleRateHz
}

func readSourceFormat(r io.Reader) sourceFormatHeader {
	if r == nil {
		return sourceFormatHeader{}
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
		return sourceFormatHeader{}
	}
	section := io.NewSectionReader(tagdata.ReaderAt(rs), start, end-start)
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

func inspectAudioHeader(file io.ReaderAt, size int64) sourceFormatHeader {
	header, _ := detectAudioFile(file, size)
	switch header.kind {
	case audioFileAC3, audioFileEAC3, audioFileTrueHD:
		return inspectDolbyStream(file, header)
	case audioFileMatroska:
		var limit int64
		if _, streaming := file.(*sourceFormatPrefix); streaming {
			limit = maxSourceFormatPrefix
		}
		codec, rate := ebml.Inspect(file, size, limit)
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
		var wavPack [dsdHeader.WavPackHeaderSize]byte
		if _, err := file.ReadAt(wavPack[:], 0); err == nil && dsdHeader.IsWavPackDSD(wavPack[:]) {
			result := audioFileHeader{kind: audioFileWavPackDSD}
			if rate := dsdHeader.WavPackSampleRate(file, wavPack[:], size); rate != 0 {
				result.format = sourceFormatHeader{codec: dsdHeader.Identifier, sampleRateHz: rate}
			}
			return result, nil
		}
	case dsdHeader.DSFSignature:
		kindDSD = audioFileDSF
	case "FRM8":
		var form [dsdHeader.DSDIFFPrefixSize]byte
		copy(form[:], filePrefix[:])
		if _, err := file.ReadAt(form[len(filePrefix):], int64(len(filePrefix))); err == nil && dsdHeader.MatchDSDIFF(form[:]) {
			kindDSD = audioFileDFF
		}
	}
	if kindDSD != audioFileUnknown {
		result := audioFileHeader{kind: kindDSD}
		// Inspect the format without requiring the bounded probe to contain audio.
		if rate := dsdHeader.SampleRate(file, math.MaxInt64, result.formatName()); rate != 0 {
			result.format = sourceFormatHeader{codec: dsdHeader.Identifier, sampleRateHz: rate}
		}
		return result, nil
	}
	switch {
	case apeHeader.MatchPrefix(filePrefix[:]):
		return inspectAPE(file, size, 0), nil
	case string(filePrefix[:4]) == flacHeader.Signature:
		result := audioFileHeader{kind: audioFileFLAC}
		info, err := flacHeader.ReadStreamHeader(io.NewSectionReader(file, 0, size))
		if err == nil && info.MinBlockSize >= 16 && info.MaxBlockSize >= 16 {
			result.format = sourceFormat(flacHeader.Identifier, info.SampleRate)
		}
		return result, nil
	case ogg.MatchPrefix(filePrefix[:len(ogg.Signature)]):
		return audioFileHeader{kind: audioFileOgg}, nil
	case waveHeader.Sniff(filePrefix[:]):
		return audioFileHeader{
			kind:   audioFileWAV,
			format: inspectWAV(file, size),
		}, nil
	case aiffHeader.MatchPrefix(filePrefix[:], aiffHeader.Format):
		return audioFileHeader{
			kind:   audioFileAIFF,
			format: inspectAIFF(file, size, false),
		}, nil
	case aiffHeader.MatchPrefix(filePrefix[:], aiffHeader.AIFCFormat):
		return audioFileHeader{
			kind:   audioFileAIFC,
			format: inspectAIFF(file, size, true),
		}, nil
	}

	if binary.BigEndian.Uint16(filePrefix[:]) == truehdHeader.TimestampSync && size >= truehdHeader.StreamPrefixSize {
		var prefix [truehdHeader.StreamPrefixSize]byte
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

	if ebml.MatchPrefix(filePrefix[:]) {
		// The decoder validates the document type and selects its audio track.
		return audioFileHeader{kind: audioFileMatroska}, nil
	}
	kind := audioFileUnknown
	if mp4.MatchPrefix(filePrefix[:]) {
		// The metadata probe scans a bounded run of boxes. The decoder
		// checks the actual track codec, including in fragmented files.
		kind = audioFileMP4
		if codecID, rate, trackOffset := mp4.Inspect(file, size); codecID != "" {
			return audioFileHeader{
				kind:        kind,
				format:      sourceFormat(codecID, rate),
				trackOffset: trackOffset,
			}, nil
		}
	}
	offset := int64(0)
	if string(filePrefix[:len(wire.Signature)]) == wire.Signature {
		var ok bool
		if apeOffset, found := apeHeader.PayloadAfterID3(file, size); found {
			return inspectAPE(file, size, apeOffset), nil
		}
		offset, ok = wire.LeadingSize(filePrefix[:])
		if !ok {
			return audioFileHeader{}, nil
		}
	}
	rate, _ := mp3Header.Probe(file, size, offset)
	if rate == 0 {
		if rate := adts.SampleRate(file, size, offset); rate != 0 {
			return audioFileHeader{
				kind:   audioFileADTS,
				format: sourceFormat(adts.Identifier, rate),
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

func sourceFormat(codec string, rate int) sourceFormatHeader {
	if rate > 0 && rate <= 1_048_575 {
		return sourceFormatHeader{
			codec:        codec,
			sampleRateHz: rate,
		}
	}
	return sourceFormatHeader{}
}

func inspectWAV(file io.ReaderAt, size int64) sourceFormatHeader {
	codec, rate := waveHeader.Inspect(file, size)
	return sourceFormat(codec, rate)
}

func inspectAIFF(file io.ReaderAt, size int64, compressed bool) sourceFormatHeader {
	name, rate := aiffHeader.Inspect(file, size, compressed)
	return sourceFormat(name, rate)
}

func inspectAPE(file io.ReaderAt, size, offset int64) audioFileHeader {
	if offset != 0 {
		file = io.NewSectionReader(file, offset, size-offset)
	}
	return audioFileHeader{
		kind: audioFileAPE, offset: offset,
		format: sourceFormatHeader{codec: apeHeader.Identifier, sampleRateHz: apeHeader.SampleRate(file)},
	}
}
