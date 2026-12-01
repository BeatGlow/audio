package bitstream

import (
	"io"
	"math"
	"strings"

	"github.com/BeatGlow/audio/codec/aac/adts"
	"github.com/BeatGlow/audio/codec/dolby/ac3"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	opusheader "github.com/BeatGlow/audio/codec/opus/header"
	truehdstream "github.com/BeatGlow/audio/codec/truehd/bitstream"
	vorbisheader "github.com/BeatGlow/audio/codec/vorbis/header"
	waveHeader "github.com/BeatGlow/audio/codec/wave/header"
)

// Inspect stops at the first track table or the first cluster.
// It reads track headers only. For a bounded prefix, pass its byte limit
// as prefixLimit. For a complete file, pass zero.
func Inspect(file io.ReaderAt, size, prefixLimit int64) (codec string, sampleRateHz int) {
	bound := int64(maxMatroskaHeader)
	if prefixLimit > 0 {
		// The prefix cap is not the file size. A finite Segment can describe
		// the whole file while its Tracks element fits within the prefix.
		size, bound = math.MaxInt64, prefixLimit
	}
	header, err := readMatroskaElement(file, 0, size)
	if err != nil || header.id != matroskaEBML || header.unknown || header.end >= bound {
		return "", 0
	}
	budget := maxMatroskaElements
	if !isMatroskaDocType(file, header, &budget) {
		return "", 0
	}
	segment, err := readMatroskaElement(file, header.end, size)
	if err != nil || segment.id != matroskaSegment {
		return "", 0
	}
	for pos := segment.body; pos < min(bound, segment.end); {
		element, err := readMatroskaTrackElement(file, pos, segment.end, &budget)
		if err != nil || element.id == matroskaCluster {
			break
		}
		if element.id == matroskaTracks && element.end <= bound {
			return matroskaTrackSourceFormat(file, element, &budget)
		}
		pos = element.end
	}
	return "", 0
}

func isMatroskaDocType(file io.ReaderAt, header matroskaElement, budget *int) bool {
	var docType string
	for pos := header.body; pos < header.end; {
		field, err := readMatroskaTrackElement(file, pos, header.end, budget)
		if err != nil {
			return false
		}
		pos = field.end
		if field.id != matroskaDocType {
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

func matroskaTrackSourceFormat(file io.ReaderAt, table matroskaElement, budget *int) (string, int) {
	tracks, err := readMatroskaTrackTables(file, []matroskaElement{table}, matroskaAudioCodecs(), budget)
	if err != nil {
		return "", 0
	}
	track := tracks[0]
	if track.audio.end == 0 || track.readAudioMetadata(file, budget) != nil {
		return "", 0
	}
	codec := strings.TrimPrefix(track.codecID, "A_")
	switch {
	case strings.HasPrefix(track.codecID, matroskaAAC):
		codec = adts.Identifier
	case track.codecID == matroskaPCMLittle || track.codecID == matroskaPCMBig || track.codecID == matroskaPCMFloat:
		codec = waveHeader.Identifier
	case track.codecID == matroskaOpus:
		codec = opusheader.Identifier
	case track.codecID == matroskaVorbis:
		codec = vorbisheader.Identifier
	case track.codecID == matroskaAC3:
		codec = ac3.Identifier
	case track.codecID == matroskaEAC3:
		codec = eac3.Identifier
	case track.codecID == matroskaTrueHD:
		codec = truehdstream.Identifier
	}
	return codec, track.rate
}
