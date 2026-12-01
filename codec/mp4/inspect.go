// Package mp4 inspects the MP4 container.
package mp4

import (
	"bytes"
	"encoding/binary"
	"io"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio/codec/aac/adts"
	"github.com/BeatGlow/audio/codec/aac/config"
	alacHeader "github.com/BeatGlow/audio/codec/alac/header"
	opusHeader "github.com/BeatGlow/audio/codec/opus/header"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Format identifies the MP4 container.
const Format = "MP4"

// MatchPrefix reports whether the prefix identifies an MP4 container.
func MatchPrefix(prefix []byte) bool {
	if len(prefix) < 8 {
		return false
	}
	switch string(prefix[4:8]) {
	case "ftyp", "moov", "mdat", "free", "skip", "wide", "pdin", "uuid":
		return true
	}
	return false
}

// ReadTrackMetadata reads metadata for the selected track without opening PCM.
func ReadTrackMetadata(file io.ReaderAt, size, trackOffset int64) (tagdata.Result, error) {
	return box.ReadTags(file, size, trackOffset)
}

type streamFormat struct {
	codec  string
	rateHz int
}

func sourceFormat(codec string, rate int) streamFormat {
	if rate < 1 || rate > 1_048_575 {
		return streamFormat{}
	}
	return streamFormat{codec: codec, rateHz: rate}
}

type mediaAtom struct {
	name             string
	start, body, end int64
}

// Inspect seeks across atom headers, including a potentially large mdat.
// The only payload decoded is one bounded audio configuration box.
func Inspect(file io.ReaderAt, size int64) (codec string, sampleRateHz int, trackOffset int64) {
	var format streamFormat
	var selectedTrack int64
	budget := 256
	path := [...]string{"moov", "trak", "mdia", "minf", "stbl", "stsd"}
	var visit func(int64, int64, int) bool
	visit = func(start, end int64, level int) bool {
		return walkMediaAtoms(file, start, end, &budget, func(atom mediaAtom) bool {
			if atom.name != path[level] {
				return false
			}
			if level+1 != len(path) {
				if !visit(atom.body, atom.end, level+1) {
					return false
				}
				if level == 1 {
					selectedTrack = atom.start
				}
				return true
			}
			return walkMediaAtoms(file, atom.body+8, atom.end, &budget, func(entry mediaAtom) bool {
				if entry.name != "mp4a" && entry.name != "alac" && entry.name != "Opus" {
					return false
				}
				format = inspectMP4AudioEntry(file, entry, &budget)
				return format.codec != ""
			})
		})
	}
	visit(0, size, 0)
	return format.codec, format.rateHz, selectedTrack
}

func inspectMP4AudioEntry(file io.ReaderAt, entry mediaAtom, budget *int) streamFormat {
	var header [28]byte
	if entry.body+int64(len(header)) > entry.end {
		return streamFormat{}
	}
	if _, err := file.ReadAt(header[:], entry.body); err != nil {
		return streamFormat{}
	}
	version := binary.BigEndian.Uint16(header[8:10])
	if entry.name == "alac" {
		offset := entry.body + int64(len(header))
		if version == 1 {
			offset += 16 // QuickTime sound sample description extension.
		}
		if version > 1 || offset >= entry.end || entry.end-offset > 4096 {
			return streamFormat{}
		}
		cookie := make([]byte, entry.end-offset)
		if _, err := file.ReadAt(cookie, offset); err != nil {
			return streamFormat{}
		}
		return sourceFormat(alacHeader.Identifier, alacHeader.SampleRate(cookie))
	}
	if version != 0 {
		return streamFormat{}
	}
	configBox := "esds"
	if entry.name == "Opus" {
		configBox = "dOps"
	}
	var format streamFormat
	walkMediaAtoms(file, entry.body+int64(len(header)), entry.end, budget, func(atom mediaAtom) bool {
		if atom.name != configBox || atom.end-atom.start > 4096 {
			return false
		}
		data := make([]byte, atom.end-atom.body)
		if _, err := file.ReadAt(data, atom.body); err != nil {
			return false
		}
		if entry.name == "Opus" {
			if _, err := box.ParseDOps(data); err == nil {
				format = sourceFormat(opusHeader.Identifier, 48000)
			}
		} else {
			format = sourceFormat(adts.Identifier, decodeAACDescriptor(data))
		}
		return format.codec != ""
	})
	return format
}

func decodeAACDescriptor(data []byte) int {
	rawConfig, objectType, err := box.ParseEsds(data)
	if err != nil || len(rawConfig) < 2 {
		return 0
	}
	switch objectType {
	case 0x40, 0x66, 0x67, 0x68: // MPEG-4 Audio or one of the MPEG-2 AAC profiles.
	default:
		return 0
	}
	if asc, err := config.ParseASC(rawConfig); err == nil {
		if asc.SBR == 1 {
			return asc.ExtensionSamplingFrequency
		}
		return asc.SamplingFrequency
	}
	audio, err := aac.DecodeAudioSpecificConfig(bytes.NewReader(rawConfig))
	if err != nil {
		return 0
	}
	if audio.ExtensionFrequency != 0 {
		return audio.ExtensionFrequency
	}
	return audio.SamplingFrequency
}

func walkMediaAtoms(file io.ReaderAt, start, end int64, budget *int, visit func(mediaAtom) bool) bool {
	var scratch [16]byte
	for start <= end-8 && *budget > 0 {
		(*budget)--
		child, err := box.ReadFileBox(file, start, end, &scratch)
		if err != nil {
			return false
		}
		if visit(mediaAtom{
			name:  child.Type.String(),
			start: start,
			body:  child.Body,
			end:   child.End,
		}) {
			return true
		}
		start = child.End
	}
	return false
}
