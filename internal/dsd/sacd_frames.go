package dsd

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/media"
)

// SACDFrameSamples is the number of one-bit samples per channel in one SACD
// frame, a seventy-fifth of a second at 2822400 Hz.
const SACDFrameSamples = sacdFrameBytes * 8

// SACDRate is the one-bit sample rate of an SACD.
const SACDRate = sacdRate

// seekProbeSectors bounds the scan for a frame start while seeking.
const seekProbeSectors = 64

// SACDDisc reads the audio areas of an SACD image or disc. It reads from the
// input at any offset, so one disc serves several readers.
type SACDDisc struct{ image *sacdImage }

// SACDArea describes one audio area of a disc.
type SACDArea struct {
	Multichannel bool // False for the stereo area.
	Channels     int
	Frames       uint64   // Frames in the area, at 75 per second.
	TrackStarts  []uint64 // First frame of each track.
	TrackFrames  []uint64 // Length in frames of each track.
	DST          bool     // The area stores DST coded frames.

	area sacdImageArea
}

// OpenSACDDisc recognizes an SACD image with plain, 2064-byte or 2054-byte
// sectors, or a disc device that exposes decrypted sectors.
func OpenSACDDisc(input io.ReaderAt, size int64) (*SACDDisc, error) {
	image, err := openSACDImage(input, size)
	if err != nil {
		return nil, err
	}
	return &SACDDisc{image}, nil
}

// Areas lists the readable audio areas, stereo first. A disc without one
// fails with media.ErrUnsupported.
func (d *SACDDisc) Areas() ([]SACDArea, error) {
	master, err := d.image.readMaster()
	if err != nil {
		return nil, err
	}
	var areas []SACDArea
	for slot := uint32(0); slot < 2; slot++ {
		area, err := d.image.readArea(master, slot)
		if err != nil {
			continue
		}
		areas = append(areas, SACDArea{
			Multichannel: slot == 1,
			Channels:     area.channels,
			Frames:       area.frames,
			TrackStarts:  area.trackStarts,
			TrackFrames:  area.trackFrames,
			DST:          d.image.storesDST(area),
			area:         area,
		})
	}
	if len(areas) == 0 {
		return nil, fmt.Errorf("%w: SACD audio area unavailable", media.ErrUnsupported)
	}
	return areas, nil
}

// storesDST looks at the first audio sectors of an area for the coding of
// its frames.
func (i *sacdImage) storesDST(area sacdImageArea) bool {
	for s := uint64(0); s < seekProbeSectors*4 && uint64(area.firstSector)+s <= uint64(area.lastSector); s++ {
		sector, err := i.readSectors(uint32(uint64(area.firstSector)+s), 1)
		if err != nil {
			return false
		}
		if _, _, packets := sacdSectorHeader(sector); packets > 0 {
			return sector[0]&1 != 0
		}
	}
	return false
}

// sacdSectorHeader returns the count of frame start records and audio
// packets in a sector, and the offset of the first record.
func sacdSectorHeader(sector []byte) (records, offset, packets int) {
	if len(sector) != sacdLogicalSectorBytes {
		return 0, 0, 0
	}
	header := sector[0]
	records, packets = int(header>>2&7), int(header>>5)
	offset = 1 + packets*2
	size := 3
	if header&1 != 0 {
		size = 4
	}
	if offset+records*size > len(sector) {
		return 0, 0, 0
	}
	return records, offset, packets
}

// firstFrameAt returns the number of the first frame that starts in the
// sector at index s of the area or soon after it.
func (r *sacdFrameReader) firstFrameAt(s uint64) (uint64, bool) {
	limit := s + seekProbeSectors
	for ; s < limit && uint64(r.area.firstSector)+s <= uint64(r.area.lastSector); s++ {
		sector, err := r.image.readSectors(uint32(uint64(r.area.firstSector)+s), 1)
		if err != nil {
			return 0, false
		}
		if records, offset, _ := sacdSectorHeader(sector); records > 0 {
			return uint64(sacdTimecodeFrame(sector[offset : offset+3])), true
		}
	}
	return 0, false
}

// seek moves the reader to the last sector that starts at or before a frame
// and discards what it read.
func (r *sacdFrameReader) seek(position uint64) {
	count := uint64(r.area.lastSector) - uint64(r.area.firstSector) + 1
	probe := func(s uint64) bool {
		number, ok := r.firstFrameAt(s)
		return ok && number <= position
	}
	lo, hi := uint64(0), count
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		if probe(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	r.sector, r.position = lo, position
	r.nextAcceptable = 0
	r.assembling, r.lookahead, r.ready, r.pending, r.terminal = nil, nil, nil, nil, false
}

// SACDFrame is one frame of an area as stored.
type SACDFrame struct {
	Number  uint64
	DST     bool   // Data is a DST frame.
	Missing bool   // The disc has no frame here and Data is empty.
	Data    []byte // Channel-interleaved bytes, or a DST frame.
}

// DSD returns the frame as DSD bytes, interleaved by channel: DST decoded,
// a missing frame as the idle pattern 0x69 and an undecodable DST frame as
// 0x55.
func (f SACDFrame) DSD(channels int) []byte {
	fill := func(b byte) []byte {
		data := make([]byte, channels*sacdFrameBytes)
		for i := range data {
			data[i] = b
		}
		return data
	}
	switch {
	case f.Missing:
		return fill(0x69)
	case f.DST:
		data, err := DecodeDSTFrame(f.Data, channels)
		if err != nil {
			return fill(0x55)
		}
		return data
	}
	return f.Data
}

// SACDFrameReader reads the frames of a range of an area in order.
type SACDFrameReader struct {
	r   *sacdFrameReader
	end uint64
}

// NewFrameReader reads frames start up to end of the area. A cancelled ctx
// stops it.
func (d *SACDDisc) NewFrameReader(ctx context.Context, area SACDArea, start, end uint64) *SACDFrameReader {
	r := &sacdFrameReader{ctx: ctx, image: d.image, area: area.area, end: end}
	r.seek(start)
	return &SACDFrameReader{r: r, end: end}
}

// Next returns the next frame, and io.EOF after the last of the range.
func (s *SACDFrameReader) Next() (SACDFrame, error) {
	r := s.r
	if err := r.ctx.Err(); err != nil {
		return SACDFrame{}, err
	}
	if r.position >= s.end {
		return SACDFrame{}, io.EOF
	}
	frame, ok, err := r.storedFrameAtPosition()
	if err != nil {
		return SACDFrame{}, err
	}
	out := SACDFrame{Number: r.position}
	if ok && frame.number == r.position {
		out.DST, out.Data = frame.dst, frame.data
	} else {
		out.Missing = true
	}
	r.position++
	return out, nil
}

// Seek positions the reader at a frame of its range. Reading restarts near
// the frame, so a seek does not read the sectors before it.
func (s *SACDFrameReader) Seek(frame uint64) error {
	if frame > s.end {
		return errors.New("dsd: SACD seek beyond the range")
	}
	s.r.seek(frame)
	return nil
}
