package audio

import (
	"bytes"
	"encoding/binary"
	"io"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio/codec/alac"
	"github.com/BeatGlow/audio/internal/m4a/box"
)

type mediaAtom struct {
	name             string
	start, body, end int64
}

// inspectMP4Audio seeks across atom headers, including a potentially large mdat.
// The only payload decoded is one bounded audio configuration box.
func inspectMP4Audio(file io.ReaderAt, size int64) SourceFormat {
	var format SourceFormat
	budget := 256
	path := [...]string{"moov", "trak", "mdia", "minf", "stbl", "stsd"}
	var visit func(int64, int64, int) bool
	visit = func(start, end int64, level int) bool {
		return walkMediaAtoms(file, start, end, &budget, func(atom mediaAtom) bool {
			if atom.name != path[level] {
				return false
			}
			if level+1 != len(path) {
				return visit(atom.body, atom.end, level+1)
			}
			return walkMediaAtoms(file, atom.body+8, atom.end, &budget, func(entry mediaAtom) bool {
				if entry.name != "mp4a" && entry.name != "alac" {
					return false
				}
				format = inspectMP4AudioEntry(file, entry, &budget)
				return format.Codec != ""
			})
		})
	}
	visit(0, size, 0)
	return format
}

func inspectMP4AudioEntry(file io.ReaderAt, entry mediaAtom, budget *int) SourceFormat {
	var header [28]byte
	if entry.body+int64(len(header)) > entry.end {
		return SourceFormat{}
	}
	if _, err := file.ReadAt(header[:], entry.body); err != nil {
		return SourceFormat{}
	}
	version := binary.BigEndian.Uint16(header[8:10])
	if entry.name == "alac" {
		offset := entry.body + int64(len(header))
		if version == 1 {
			offset += 16 // QuickTime sound sample description extension.
		}
		if version > 1 || offset >= entry.end || entry.end-offset > 4096 {
			return SourceFormat{}
		}
		cookie := make([]byte, entry.end-offset)
		if _, err := file.ReadAt(cookie, offset); err != nil {
			return SourceFormat{}
		}
		config, err := alac.ParseMagicCookie(cookie)
		if err != nil {
			return SourceFormat{}
		}
		return sourceFormat(CodecALAC, int(config.SampleRate))
	}
	if version != 0 {
		return SourceFormat{}
	}
	var format SourceFormat
	walkMediaAtoms(file, entry.body+int64(len(header)), entry.end, budget, func(atom mediaAtom) bool {
		if atom.name != "esds" || atom.end-atom.start > 4096 {
			return false
		}
		data := make([]byte, atom.end-atom.body)
		if _, err := file.ReadAt(data, atom.body); err != nil {
			return false
		}
		format = sourceFormat(CodecAAC, decodeAACDescriptor(data))
		return format.Codec != ""
	})
	return format
}

func decodeAACDescriptor(data []byte) int {
	config, objectType, err := box.ParseEsds(data)
	if err != nil || len(config) < 2 {
		return 0
	}
	switch objectType {
	case 0x40, 0x66, 0x67, 0x68: // MPEG-4 Audio or one of the MPEG-2 AAC profiles.
	default:
		return 0
	}
	audio, err := aac.DecodeAudioSpecificConfig(bytes.NewReader(config))
	if err != nil {
		return 0
	}
	if audio.ExtensionFrequency != 0 {
		return audio.ExtensionFrequency
	}
	return audio.SamplingFrequency
}

func walkMediaAtoms(file io.ReaderAt, start, end int64, budget *int, visit func(mediaAtom) bool) bool {
	var header [16]byte
	for start <= end-8 && *budget > 0 {
		(*budget)--
		if _, err := file.ReadAt(header[:8], start); err != nil {
			return false
		}
		length := uint64(binary.BigEndian.Uint32(header[:4]))
		body := start + 8
		switch length {
		case 1:
			if end-start < 16 {
				return false
			}
			if _, err := file.ReadAt(header[8:], body); err != nil {
				return false
			}
			length = binary.BigEndian.Uint64(header[8:])
			body += 8
		case 0:
			length = uint64(end - start)
		}
		if length < uint64(body-start) || length > uint64(end-start) {
			return false
		}
		next := start + int64(length)
		if visit(mediaAtom{name: string(header[4:8]), start: start, body: body, end: next}) {
			return true
		}
		start = next
	}
	return false
}
