package dsd

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

const (
	sacdLogicalSectorBytes = 2048
	sacdFrameCountPerSec   = 75
	sacdMaxFrameBytes      = 65536
)

type sacdSectorFormat struct {
	storedBytes int64
	dataOffset  int64
	sectors     uint64
}

type sacdImage struct {
	input  io.ReaderAt
	format sacdSectorFormat
}

type sacdImageArea struct {
	slot        uint32
	channels    int
	frames      uint64
	firstSector uint32
	lastSector  uint32
	trackStarts []uint64
	trackFrames []uint64
}

func openSACDImage(input io.ReaderAt, size int64) (*sacdImage, error) {
	if input == nil || size <= 0 {
		return nil, fmt.Errorf("%w: SACD requires a sized positional reader", audio.ErrFormat)
	}
	var format sacdSectorFormat
	for _, candidate := range [...]sacdSectorFormat{
		{storedBytes: 2048, dataOffset: 0},
		{storedBytes: 2064, dataOffset: 12},
		{storedBytes: 2054, dataOffset: 6},
	} {
		position := int64(510)*candidate.storedBytes + candidate.dataOffset
		var signature [8]byte
		if position < 0 || position > size-int64(len(signature)) {
			continue
		}
		if n, err := input.ReadAt(signature[:], position); n == len(signature) && err == nil && string(signature[:]) == "SACDMTOC" {
			candidate.sectors = uint64(size / candidate.storedBytes)
			format = candidate
			break
		}
	}
	if format.storedBytes == 0 {
		return nil, fmt.Errorf("%w: not a SACD image", media.ErrUnsupported)
	}
	return &sacdImage{input: input, format: format}, nil
}

func (i *sacdImage) readSectors(first uint32, count uint16) ([]byte, error) {
	start, end := uint64(first), uint64(first)+uint64(count)
	if end < start || end > i.format.sectors || uint64(count) > uint64(math.MaxInt)/sacdLogicalSectorBytes {
		return nil, io.ErrUnexpectedEOF
	}
	data := make([]byte, int(count)*sacdLogicalSectorBytes)
	for sector := uint64(0); sector < uint64(count); sector++ {
		offset := (start+sector)*uint64(i.format.storedBytes) + uint64(i.format.dataOffset)
		dst := data[sector*sacdLogicalSectorBytes : (sector+1)*sacdLogicalSectorBytes]
		n, err := i.input.ReadAt(dst, int64(offset))
		if n != len(dst) || err != nil && err != io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		if n != len(dst) {
			return nil, io.ErrUnexpectedEOF
		}
	}
	return data, nil
}

func (i *sacdImage) readMaster() ([]byte, error) {
	master, err := i.readSectors(510, 10)
	if err != nil || len(master) < 10*sacdLogicalSectorBytes || string(master[:8]) != "SACDMTOC" || master[8] > 1 {
		return nil, fmt.Errorf("%w: invalid SACD master TOC", media.ErrUnsupported)
	}
	return master, nil
}

// readArea reads the area TOC of one slot of the master TOC, from its
// backup when the first copy is unreadable.
func (i *sacdImage) readArea(master []byte, slot uint32) (sacdImageArea, error) {
	base := 64 + int(slot)*8
	first := binary.BigEndian.Uint32(master[base:])
	backup := binary.BigEndian.Uint32(master[base+4:])
	sizeOffset := 84 + int(slot)*2
	tocSectors := binary.BigEndian.Uint16(master[sizeOffset:])
	if first == 0 || tocSectors == 0 || tocSectors > 128 {
		return sacdImageArea{}, errors.New("no area TOC")
	}
	toc, err := i.readSectors(first, tocSectors)
	if err != nil && backup != 0 {
		toc, err = i.readSectors(backup, tocSectors)
	}
	if err != nil || len(toc) < sacdLogicalSectorBytes {
		return sacdImageArea{}, errors.New("unreadable area TOC")
	}
	return parseSACDAreaTOC(toc, slot)
}

func parseSACDAreaTOC(toc []byte, slot uint32) (sacdImageArea, error) {
	if len(toc) < sacdLogicalSectorBytes || string(toc[:8]) != "TWOCHTOC" && string(toc[:8]) != "MULCHTOC" {
		return sacdImageArea{}, fmt.Errorf("%w: invalid SACD area TOC", media.ErrUnsupported)
	}
	channels := int(toc[32])
	if channels < 1 || channels > 6 {
		return sacdImageArea{}, fmt.Errorf("%w: unsupported SACD channel count", media.ErrUnsupported)
	}
	frames := uint64(sacdTimecodeFrame(toc[64:67]))
	if frames == 0 {
		return sacdImageArea{}, fmt.Errorf("%w: empty SACD audio area", media.ErrUnsupported)
	}
	count := int(toc[69])
	trackTable := -1
	timeTable := -1
	for offset := sacdLogicalSectorBytes; offset+8 <= len(toc); {
		switch string(toc[offset : offset+8]) {
		case "SACD_IGL":
			offset += 2 * sacdLogicalSectorBytes
		case "SACD_ACC":
			offset += 32 * sacdLogicalSectorBytes
		case "SACDTTxt":
			offset += sacdLogicalSectorBytes
		case "SACDTRL1":
			trackTable = offset
			offset += sacdLogicalSectorBytes
		case "SACDTRL2":
			timeTable = offset
			offset += sacdLogicalSectorBytes
		default:
			offset = len(toc)
		}
	}
	if trackTable < 0 || timeTable < 0 || timeTable+1032 > len(toc) || toc[72] == 0 && toc[73] == 0 && toc[74] == 0 && toc[75] == 0 {
		return sacdImageArea{}, fmt.Errorf("%w: area track list or audio range missing", media.ErrUnsupported)
	}
	firstSector := binary.BigEndian.Uint32(toc[72:])
	lastSector := binary.BigEndian.Uint32(toc[76:])
	if lastSector < firstSector {
		return sacdImageArea{}, fmt.Errorf("%w: reversed SACD audio sector range", media.ErrUnsupported)
	}
	area := sacdImageArea{
		slot: slot, channels: channels, frames: frames,
		firstSector: firstSector, lastSector: lastSector,
		trackStarts: make([]uint64, count), trackFrames: make([]uint64, count),
	}
	for track := 0; track < count; track++ {
		startOffset := timeTable + 8 + 4*track
		durationOffset := timeTable + 1028 + 4*track
		start := uint64(sacdTimecodeFrame(toc[startOffset : startOffset+3]))
		duration := uint64(sacdTimecodeFrame(toc[durationOffset : durationOffset+3]))
		if start > frames {
			start = frames
		}
		if duration > frames-start {
			duration = frames - start
		}
		area.trackStarts[track], area.trackFrames[track] = start, duration
	}
	return area, nil
}

func sacdTimecodeFrame(timecode []byte) uint32 {
	return (uint32(timecode[0])*60+uint32(timecode[1]))*sacdFrameCountPerSec + uint32(timecode[2])
}

type sacdStoredFrame struct {
	number    uint64
	dst       bool
	remaining int
	data      []byte
}

type sacdFrameRecord struct {
	number      uint64
	sectorCount int
}

type sacdFrameReader struct {
	ctx            context.Context
	image          *sacdImage
	area           sacdImageArea
	sector         uint64
	position, end  uint64
	nextAcceptable uint64
	assembling     *sacdStoredFrame
	ready          []sacdStoredFrame
	lookahead      *sacdStoredFrame
	pending        []byte
	terminal       bool
}

func (r *sacdFrameReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(r.pending) == 0 {
		if r.position >= r.end {
			return 0, io.EOF
		}
		frame, ok, err := r.frameAtPosition()
		if err != nil {
			return 0, err
		}
		frameSize := r.area.channels * sacdFrameBytes
		if ok && frame.number == r.position {
			r.pending = frame.data
		} else {
			r.pending = make([]byte, frameSize)
			for i := range r.pending {
				r.pending[i] = 0x69
			}
		}
		r.position++
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *sacdFrameReader) frameAtPosition() (sacdStoredFrame, bool, error) {
	frame, ok, err := r.storedFrameAtPosition()
	if err != nil || !ok {
		return sacdStoredFrame{}, false, err
	}
	if frame.dst {
		decoded, err := DecodeDSTFrame(frame.data, r.area.channels)
		if err != nil {
			frame.data = make([]byte, r.area.channels*sacdFrameBytes)
			for i := range frame.data {
				frame.data[i] = 0x55
			}
		} else {
			frame.data = decoded
		}
	}
	return frame, true, nil
}

// storedFrameAtPosition returns the frame at the read position as stored,
// still DST coded when it is.
func (r *sacdFrameReader) storedFrameAtPosition() (sacdStoredFrame, bool, error) {
	for {
		var frame sacdStoredFrame
		if r.lookahead != nil {
			frame = *r.lookahead
		} else {
			var ok bool
			var err error
			frame, ok, err = r.nextFrame()
			if err != nil || !ok {
				return sacdStoredFrame{}, false, err
			}
		}
		if frame.number < r.position {
			r.lookahead = nil
			continue
		}
		if frame.number >= r.end {
			return sacdStoredFrame{}, false, nil
		}
		if frame.number > r.position {
			r.lookahead = &frame
			return sacdStoredFrame{}, false, nil
		}
		r.lookahead = nil
		return frame, true, nil
	}
}

func (r *sacdFrameReader) nextFrame() (sacdStoredFrame, bool, error) {
	if len(r.ready) != 0 {
		frame := r.ready[0]
		r.ready = r.ready[1:]
		return frame, true, nil
	}
	if r.terminal {
		return sacdStoredFrame{}, false, nil
	}
	for uint64(r.area.firstSector)+r.sector <= uint64(r.area.lastSector) {
		if err := r.ctx.Err(); err != nil {
			return sacdStoredFrame{}, false, err
		}
		sector := uint64(r.area.firstSector) + r.sector
		data, err := r.image.readSectors(uint32(sector), 1)
		r.sector++
		if err != nil {
			break
		}
		r.processSector(data)
		if len(r.ready) != 0 {
			frame := r.ready[0]
			r.ready = r.ready[1:]
			return frame, true, nil
		}
	}
	r.terminal = true
	if r.assembling != nil && r.frameComplete(r.assembling) {
		r.deliver(*r.assembling)
	}
	r.assembling = nil
	if len(r.ready) != 0 {
		frame := r.ready[0]
		r.ready = r.ready[1:]
		return frame, true, nil
	}
	return sacdStoredFrame{}, false, nil
}

func (r *sacdFrameReader) processSector(sector []byte) {
	if len(sector) != sacdLogicalSectorBytes {
		return
	}
	header := sector[0]
	dst := header&1 != 0
	frameInfoCount := int(header >> 2 & 7)
	packetCount := int(header >> 5)
	recordSize := 3
	if dst {
		recordSize = 4
	}
	position := 1 + packetCount*2
	if position+frameInfoCount*recordSize > len(sector) {
		return
	}
	records := make([]sacdFrameRecord, frameInfoCount)
	for i := range records {
		at := position + i*recordSize
		records[i].number = uint64(sacdTimecodeFrame(sector[at : at+3]))
		if dst {
			records[i].sectorCount = int(sector[at+3] >> 2 & 31)
		}
	}
	position += frameInfoCount * recordSize
	recordIndex := 0
	for packet := 0; packet < packetCount; packet++ {
		word := binary.BigEndian.Uint16(sector[1+packet*2:])
		length := int(word & 0x7ff)
		if position+length > len(sector) {
			return
		}
		packetType := word >> 11 & 7
		if packetType == 2 {
			if word&0x8000 != 0 {
				if r.assembling != nil && r.frameComplete(r.assembling) {
					r.deliver(*r.assembling)
				}
				r.assembling = nil
				if recordIndex < len(records) {
					record := records[recordIndex]
					r.assembling = &sacdStoredFrame{
						number: record.number, dst: dst, remaining: record.sectorCount,
						data: make([]byte, 0, min(sacdMaxFrameBytes, length*2)),
					}
				}
				recordIndex++
			}
			if r.assembling != nil {
				if len(r.assembling.data)+length > sacdMaxFrameBytes {
					r.assembling = nil
				} else {
					r.assembling.data = append(r.assembling.data, sector[position:position+length]...)
					if r.assembling.dst {
						r.assembling.remaining--
					}
				}
			}
		}
		position += length
	}
}

func (r *sacdFrameReader) frameComplete(frame *sacdStoredFrame) bool {
	if len(frame.data) == 0 {
		return false
	}
	if frame.dst {
		return frame.remaining == 0
	}
	return len(frame.data) == r.area.channels*sacdFrameBytes
}

func (r *sacdFrameReader) deliver(frame sacdStoredFrame) {
	if frame.number >= r.nextAcceptable {
		r.nextAcceptable = frame.number + 1
		r.ready = append(r.ready, frame)
	}
}
