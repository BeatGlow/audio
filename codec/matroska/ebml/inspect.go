package ebml

import (
	"io"
	"math"
	"strings"

	"github.com/BeatGlow/audio/codec/aac/adts"
	"github.com/BeatGlow/audio/codec/dolby/ac3"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	opusHeader "github.com/BeatGlow/audio/codec/opus/header"
	truehdHeader "github.com/BeatGlow/audio/codec/truehd/header"
	vorbisHeader "github.com/BeatGlow/audio/codec/vorbis/header"
	waveHeader "github.com/BeatGlow/audio/codec/wave/header"
)

// Inspect stops at the first track table or the first cluster.
// It reads track headers only. For a bounded prefix, pass its byte limit
// as prefixLimit. For a complete file, pass zero.
func Inspect(file io.ReaderAt, size, prefixLimit int64) (codec string, sampleRateHz int) {
	bound := int64(MaxHeader)
	if prefixLimit > 0 {
		// The prefix cap is not the file size. A finite Segment can describe
		// the whole file while its Tracks element fits within the prefix.
		size, bound = math.MaxInt64, prefixLimit
	}
	header, err := ReadElement(file, 0, size)
	if err != nil || header.id != IDEBML || header.unknown || header.end >= bound {
		return "", 0
	}
	budget := MaxElements
	if !isMatroskaDocType(file, header, &budget) {
		return "", 0
	}
	segment, err := ReadElement(file, header.end, size)
	if err != nil || segment.id != IDSegment {
		return "", 0
	}
	for pos := segment.body; pos < min(bound, segment.end); {
		element, err := readMatroskaTrackElement(file, pos, segment.end, &budget)
		if err != nil || element.id == IDCluster {
			break
		}
		if element.id == IDTracks && element.end <= bound {
			return matroskaTrackSourceFormat(file, element, &budget)
		}
		pos = element.end
	}
	return "", 0
}

func isMatroskaDocType(file io.ReaderAt, header Element, budget *int) bool {
	var docType string
	for pos := header.body; pos < header.end; {
		field, err := readMatroskaTrackElement(file, pos, header.end, budget)
		if err != nil {
			return false
		}
		pos = field.end
		if field.id != IDDocType {
			continue
		}
		size := field.end - field.body
		if docType != "" || size == 0 || size > 32 {
			return false
		}
		var data [32]byte
		if _, err := file.ReadAt(data[:size], field.body); err != nil {
			return false
		}
		docType = strings.TrimRight(string(data[:size]), "\x00")
		if docType == "" {
			return false
		}
	}
	return docType == "matroska" || docType == "webm"
}

func matroskaTrackSourceFormat(file io.ReaderAt, table Element, budget *int) (string, int) {
	tracks, err := readMatroskaTrackTables(file, []Element{table}, AudioCodecs(), budget)
	if err != nil {
		return "", 0
	}
	track := tracks[0]
	if track.audio.end == 0 || track.readAudioMetadata(file, budget) != nil {
		return "", 0
	}
	codec := strings.TrimPrefix(track.CodecID, "A_")
	switch {
	case strings.HasPrefix(track.CodecID, CodecAAC):
		codec = adts.Identifier
	case track.CodecID == CodecPCMLittle || track.CodecID == CodecPCMBig || track.CodecID == CodecPCMFloat:
		codec = waveHeader.Identifier
	case track.CodecID == CodecFLAC:
		codec = flacHeader.Identifier
	case track.CodecID == CodecOpus:
		codec = opusHeader.Identifier
	case track.CodecID == CodecVorbis:
		codec = vorbisHeader.Identifier
	case track.CodecID == CodecAC3:
		codec = ac3.Identifier
	case track.CodecID == CodecEAC3:
		codec = eac3.Identifier
	case track.CodecID == CodecTrueHD:
		codec = truehdHeader.Identifier
	}
	return codec, track.RateHz
}
