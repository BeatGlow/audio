package wave

import (
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio/internal/iff"
	"github.com/BeatGlow/audio/media"
)

const (
	smplChunk      = "smpl"
	smplHeaderSize = 36 // Nine DWORDs before the loops.
	smplLoopSize   = 24 // Six DWORDs per loop.
	maxSmplLoops   = 256
	maxSmplBytes   = smplHeaderSize + maxSmplLoops*smplLoopSize
)

// decodeSmpl reads a sampler chunk, as the Multimedia Programming Interface
// and Data Specifications 1.0 lay it out: manufacturer, product, sample
// period, MIDI unity note, MIDI pitch fraction, SMPTE format, SMPTE offset,
// loop count and sampler data size, then the loops. Each loop is a cue
// point ID, a type (0 forward, 1 alternating, 2 backward, others reserved
// or vendor specific), a start and an inclusive end, a fraction and a play
// count. The specification calls the start and end byte offsets, but
// writers store sample frames, as read here. Loops of another type, or
// whose end is before the start, are left out. A unity note above 127
// reads as none. It returns nil when body is shorter than the header.
func decodeSmpl(body []byte) *media.SamplerInfo {
	if len(body) < smplHeaderSize {
		return nil
	}
	le := binary.LittleEndian
	info := &media.SamplerInfo{UnityNote: -1}
	if note := le.Uint32(body[12:]); note <= 127 {
		info.UnityNote = int(note)
	}
	count := int(min(le.Uint32(body[28:]), maxSmplLoops))
	for i := range count {
		at := smplHeaderSize + i*smplLoopSize
		if at+smplLoopSize > len(body) {
			break
		}
		loop := body[at : at+smplLoopSize]
		var mode media.LoopMode
		switch le.Uint32(loop[4:]) {
		case 0:
			mode = media.LoopForward
		case 1:
			mode = media.LoopAlternating
		case 2:
			mode = media.LoopBackward
		default:
			continue
		}
		start, end := int64(le.Uint32(loop[8:])), int64(le.Uint32(loop[12:]))
		if end < start {
			continue
		}
		info.Loops = append(info.Loops, media.Loop{Start: start, End: end + 1, Mode: mode})
	}
	return info
}

// readSmpl reads the payload of a sampler chunk of length bytes.
func readSmpl(r io.Reader, length int64) (*media.SamplerInfo, error) {
	body := make([]byte, min(length, maxSmplBytes))
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return decodeSmpl(body), nil
}

// findSmpl reads the sampler chunk of a random-access file, which writers
// often put after the audio. A file whose chunks do not walk with 32-bit
// sizes, such as an RF64 file with a sampler chunk after the audio, reads
// as having none.
func findSmpl(at io.ReaderAt, size int64) *media.SamplerInfo {
	offset, length := iff.ChunkBounds(at, size, smplChunk, binary.LittleEndian)
	if length == 0 {
		return nil
	}
	info, err := readSmpl(io.NewSectionReader(at, offset, length), length)
	if err != nil {
		return nil
	}
	return info
}
