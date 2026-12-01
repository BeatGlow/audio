package codec

import (
	"io"
	"math"
	"strings"

	"github.com/BeatGlow/audio/codec/aac/adts"

	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	vorbisstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
)

// inspectMatroskaAudio stops at the first track table or the first cluster.
// It does not use the decoder's packet scan or inspect codec-private blobs.
func inspectMatroskaAudio(file io.ReaderAt, size int64) SourceFormat {
	bound := int64(maxMatroskaHeader)
	if _, streaming := file.(*sourceFormatPrefix); streaming {
		// The prefix cap is not the file size. A finite Segment can describe
		// the whole file while its Tracks element fits within the prefix.
		size, bound = math.MaxInt64, maxSourceFormatPrefix
	}
	header, err := readMatroskaElement(file, 0, size)
	if err != nil || header.id != matroskaEBML || header.unknown || header.end >= bound {
		return SourceFormat{}
	}
	budget := maxMatroskaElements
	if !isMatroskaDocType(file, header, &budget) {
		return SourceFormat{}
	}
	segment, err := readMatroskaElement(file, header.end, size)
	if err != nil || segment.id != matroskaSegment {
		return SourceFormat{}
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
	return SourceFormat{}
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

func matroskaTrackSourceFormat(file io.ReaderAt, table matroskaElement, budget *int) SourceFormat {
	tracks, err := readMatroskaTrackTables(file, []matroskaElement{table}, matroskaAudioCodecs(), budget)
	if err != nil {
		return SourceFormat{}
	}
	track := tracks[0]
	if track.audio.end == 0 || track.readAudioMetadata(file, budget) != nil {
		return SourceFormat{}
	}
	codec := strings.TrimPrefix(track.codecID, "A_")
	switch {
	case strings.HasPrefix(track.codecID, matroskaAAC):
		codec = adts.Identifier
	case track.codecID == matroskaPCMLittle || track.codecID == matroskaPCMBig || track.codecID == matroskaPCMFloat:
		codec = CodecPCM
	case track.codecID == matroskaOpus:
		codec = opusstream.Identifier
	case track.codecID == matroskaVorbis:
		codec = vorbisstream.Identifier
	case track.codecID == matroskaAC3:
		codec = "AC-3"
	case track.codecID == matroskaEAC3:
		codec = "E-AC-3"
	case track.codecID == matroskaTrueHD:
		codec = "TrueHD"
	}
	return sourceFormat(codec, track.rate)
}
