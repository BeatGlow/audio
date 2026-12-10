package aiff

import (
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio/internal/iff"
	"github.com/BeatGlow/audio/media"
)

const (
	instChunk  = "INST"
	markChunk  = "MARK"
	instSize   = 20 // The fields up to the end of the release loop.
	maxMarkers = 1024
)

// readSampler reads the INST chunk and the MARK chunk that its sustain loop
// names, as AIFF 1.3 lays them out. INST holds the base note, detune, low
// and high note, low and high velocity, gain, then the sustain and release
// loops, each a play mode (0 none, 1 forward, 2 forward and backward) and
// the IDs of its begin and end markers. A MARK entry is an ID, a position
// in sample frames and a padded Pascal string. A marker lies before the
// frame at its position, so the end marker's position is the exclusive end.
// Only the sustain loop is read. It returns nil without an INST chunk.
func readSampler(at io.ReaderAt, size int64) *media.SamplerInfo {
	var inst [instSize]byte
	if iff.ReadChunk(at, size, instChunk, binary.BigEndian, inst[:]) < len(inst) {
		return nil
	}
	info := &media.SamplerInfo{UnityNote: -1}
	if note := int8(inst[0]); note >= 0 {
		info.UnityNote = int(note)
	}
	be := binary.BigEndian
	var mode media.LoopMode
	switch be.Uint16(inst[8:]) {
	case 1:
		mode = media.LoopForward
	case 2:
		mode = media.LoopAlternating
	default:
		return info
	}
	begin, end := int16(be.Uint16(inst[10:])), int16(be.Uint16(inst[12:]))
	markers := readMarkers(at, size)
	start, ok1 := markers[begin]
	stop, ok2 := markers[end]
	if ok1 && ok2 && start < stop {
		info.Loops = []media.Loop{{Start: start, End: stop, Mode: mode}}
	}
	return info
}

// readMarkers returns the positions of the MARK chunk by marker ID.
func readMarkers(at io.ReaderAt, size int64) map[int16]int64 {
	offset, length := iff.ChunkBounds(at, size, markChunk, binary.BigEndian)
	if length < 2 {
		return nil
	}
	body := make([]byte, min(length, 2+maxMarkers*(6+256)))
	if _, err := at.ReadAt(body, offset); err != nil {
		return nil
	}
	count := int(min(binary.BigEndian.Uint16(body), maxMarkers))
	markers := make(map[int16]int64, count)
	pos := 2
	for range count {
		if pos+7 > len(body) {
			break
		}
		id := int16(binary.BigEndian.Uint16(body[pos:]))
		markers[id] = int64(binary.BigEndian.Uint32(body[pos+2:]))
		text := 1 + int(body[pos+6])
		pos += 6 + text + text%2
	}
	return markers
}
