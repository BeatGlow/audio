// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

// Package truehd parses framed TrueHD (FBA) access units and reconstructs
// channel-based PCM for the supported restart syntax and layouts.
//
// The parser and decoder are adapted from truehdd's Apache-2.0 truehd crate. See
// UPSTREAM.md for the pinned source and LICENSE and NOTICE for attribution.
package truehd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// CodecName is the canonical name for TrueHD audio.
const CodecName = "TrueHD"

const (
	// MaxAccessUnitSize follows from the 12-bit length in 16-bit words.
	MaxAccessUnitSize = 2 * 0xfff
	maxSubstreams     = 4
	objectSubstream   = 3
	majorSyncFBA      = 0xf8726fba
	majorSyncFBB      = 0xf8726fbb
)

var (
	ErrMalformed   = errors.New("malformed TrueHD access unit")
	ErrUnsupported = errors.New("unsupported TrueHD syntax")
)

// Format is the stream configuration established by the most recent major
// sync. PresentationMasks lists the substreams needed for each presentation.
// The highest set bit names the substream that completes the presentation.
type Format struct {
	SampleRate             int
	SamplesPerAccessUnit   int
	SubstreamCount         int
	SixChannelAssignment   uint8
	EightChannelAssignment uint16
	PresentationMasks      [maxSubstreams]uint8
}

// AccessUnit holds validated framing and borrowed slices of one input unit.
// Substreams beyond Format.SubstreamCount are empty.
type AccessUnit struct {
	Format      Format
	MajorSync   bool
	InputTiming uint16
	Substreams  [maxSubstreams]Substream
	Auxiliary   []byte
}

// Substream holds the coded blocks, alignment, and optional terminator in
// Payload. The directory and checksum bytes are excluded from Payload.
type Substream struct {
	Payload     []byte
	HasChecksum bool
	HasRestart  bool
	Restart     RestartHeader
}

// Parser carries the configuration from one access unit to the next.
// Its zero value expects an access unit starting with a major sync.
type Parser struct {
	format Format
}

// AccessUnitSize reads the length from the first two bytes. The caller must
// gather that many bytes before passing the unit to Parser.Parse.
func AccessUnitSize(prefix []byte) (int, error) {
	if len(prefix) < 2 {
		return 0, io.ErrUnexpectedEOF
	}
	size := int(binary.BigEndian.Uint16(prefix)&0x0fff) * 2
	if size < 8 {
		return 0, fmt.Errorf("%w: access unit size %d", ErrMalformed, size)
	}
	return size, nil
}

// Parse validates one complete access unit. On failure the last valid
// configuration is retained. To resume at a new major sync, use a zero Parser.
func (p *Parser) Parse(data []byte) (AccessUnit, error) {
	size, err := AccessUnitSize(data)
	if err != nil {
		return AccessUnit{}, err
	}
	if len(data) < size {
		return AccessUnit{}, io.ErrUnexpectedEOF
	}
	if len(data) != size {
		return AccessUnit{}, fmt.Errorf("%w: got %d bytes for an access unit of %d bytes", ErrMalformed, len(data), size)
	}
	unit := AccessUnit{
		Format:      p.format,
		InputTiming: binary.BigEndian.Uint16(data[2:4]),
	}
	directoryStart := 4
	switch binary.BigEndian.Uint32(data[4:8]) {
	case majorSyncFBA:
		unit.MajorSync = true
		unit.Format, directoryStart, err = parseMajorSync(data)
		if err != nil {
			return AccessUnit{}, err
		}
	case majorSyncFBB:
		return AccessUnit{}, fmt.Errorf("%w: FBB major sync", ErrUnsupported)
	default:
		if unit.Format.SubstreamCount == 0 {
			return AccessUnit{}, fmt.Errorf("%w: missing initial major sync", ErrMalformed)
		}
	}
	if err := unit.parseSubstreams(data, directoryStart); err != nil {
		return AccessUnit{}, err
	}
	p.format = unit.Format
	return unit, nil
}

func parseMajorSync(data []byte) (Format, int, error) {
	const baseEnd = 30 // Four-byte AU header plus 26-byte major sync body.
	if len(data) < baseEnd+2 {
		return Format{}, 0, fmt.Errorf("%w: short major sync", ErrMalformed)
	}
	end := baseEnd
	if data[29]&1 != 0 {
		end += 2 + int(data[30]>>3&0x1e)
	}
	if len(data) < end+2 {
		return Format{}, 0, fmt.Errorf("%w: short extended major sync", ErrMalformed)
	}
	if checksum16(data[4:end]) != binary.BigEndian.Uint16(data[end:end+2]) {
		return Format{}, 0, fmt.Errorf("%w: major sync CRC", ErrMalformed)
	}
	if binary.BigEndian.Uint16(data[12:14]) != 0xb752 || data[14]&0x40 != 0 {
		return Format{}, 0, fmt.Errorf("%w: invalid FBA major sync flags or signature", ErrMalformed)
	}

	rateCode := data[8] >> 4
	var rate, samples int
	switch {
	case rateCode <= 2:
		rate, samples = 48000<<rateCode, 40<<rateCode
	case rateCode >= 8 && rateCode <= 10:
		rate, samples = 44100<<(rateCode-8), 40<<(rateCode-8)
	default:
		return Format{}, 0, fmt.Errorf("%w: sample rate code %d", ErrUnsupported, rateCode)
	}
	count := int(data[20] >> 4)
	if count < 1 || count > maxSubstreams {
		return Format{}, 0, fmt.Errorf("%w: substream count %d", ErrMalformed, count)
	}
	info := data[21]
	masks := [maxSubstreams]uint8{1, info >> 2 & 3, info >> 4 & 7}
	if info&0x80 != 0 {
		masks[objectSubstream] = (1 << objectSubstream) | (7 ^ (7 >> (data[20] & 3)))
	}
	for _, mask := range masks {
		if mask>>count != 0 {
			return Format{}, 0, fmt.Errorf("%w: presentation uses undeclared substreams", ErrMalformed)
		}
	}
	assignment := binary.BigEndian.Uint32(data[8:12])
	return Format{
		SampleRate:             rate,
		SamplesPerAccessUnit:   samples,
		SubstreamCount:         count,
		SixChannelAssignment:   uint8(assignment >> 15 & 31),
		EightChannelAssignment: uint16(assignment & 0x1fff),
		PresentationMasks:      masks,
	}, end + 2, nil
}

func (unit *AccessUnit) parseSubstreams(data []byte, directoryStart int) error {
	var directory [maxSubstreams]uint16
	headers := directory[:unit.Format.SubstreamCount]
	base := directoryStart
	for i := range headers {
		if len(data)-base < 2 {
			return fmt.Errorf("%w: missing substream directory", ErrMalformed)
		}
		headers[i] = binary.BigEndian.Uint16(data[base : base+2])
		base += 2
		if headers[i]&0x8000 != 0 {
			if len(data)-base < 2 {
				return fmt.Errorf("%w: short directory extension", ErrMalformed)
			}
			base += 2
		}
	}
	parity := xorBytes(data[:4]) ^ xorBytes(data[directoryStart:base])
	if (parity^(parity>>4))&0xf != 0xf {
		return fmt.Errorf("%w: access unit nibble parity", ErrMalformed)
	}

	start := base
	for i, entry := range headers {
		end := base + 2*int(entry&0xfff)
		if end <= start || end > len(data) {
			return fmt.Errorf("%w: substream %d end offset %d", ErrMalformed, i, end)
		}
		substream, err := parseSubstream(data[start:end:end], entry&0x2000 != 0)
		if err != nil {
			return fmt.Errorf("TrueHD substream %d: %w", i, err)
		}
		if substream.HasRestart != (entry&0x4000 == 0) {
			return fmt.Errorf("%w: substream %d restart flag disagrees with its payload", ErrMalformed, i)
		}
		if unit.MajorSync && !substream.HasRestart {
			return fmt.Errorf("%w: substream %d has no major sync restart header", ErrMalformed, i)
		}
		if i == 0 && substream.HasRestart && substream.Restart.SyncWord == restartSyncB {
			return fmt.Errorf("%w: substream 0 uses restart syntax B", ErrMalformed)
		}
		if substream.HasRestart && substream.Restart.SyncWord == restartSyncC &&
			(i != objectSubstream || unit.Format.PresentationMasks[objectSubstream]&(1<<objectSubstream) == 0) {
			return fmt.Errorf("%w: restart syntax C outside the object substream", ErrMalformed)
		}
		unit.Substreams[i] = substream
		start = end
	}
	unit.Auxiliary = data[start:]
	return nil
}

func parseSubstream(data []byte, protected bool) (Substream, error) {
	end := len(data)
	if protected {
		if end < 4 {
			return Substream{}, fmt.Errorf("%w: short protected segment", ErrMalformed)
		}
		end -= 2
		if xorBytes(data[:end])^0xa9 != data[end] {
			return Substream{}, fmt.Errorf("%w: substream parity", ErrMalformed)
		}
		if checksum8(data[:end]) != data[end+1] {
			return Substream{}, fmt.Errorf("%w: substream CRC", ErrMalformed)
		}
	}
	segment := Substream{
		Payload:     data[:end:end],
		HasChecksum: protected,
	}
	if data[0]&0xc0 == 0xc0 {
		restart, err := parseRestartHeader(segment.Payload)
		if err != nil {
			return Substream{}, err
		}
		segment.HasRestart, segment.Restart = true, restart
	}
	return segment, nil
}
