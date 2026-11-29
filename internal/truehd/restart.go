// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

package truehd

import "fmt"

const (
	restartSyncA = 0x31ea
	restartSyncB = 0x31eb
	restartSyncC = 0x31ec
)

// RestartHeader records the channel and sample coding parameters in a
// substream's restart. ChannelAssignment maps matrix channels to output
// channels. BlockHeaderBit is relative to the substream payload.
type RestartHeader struct {
	SyncWord          uint16
	OutputTiming      uint16
	MinChannel        uint8
	MaxChannel        uint8
	MaxMatrixChannel  uint8
	DitherShift       uint8
	DitherSeed        uint32
	MaxShift          uint8
	MaxLSBs           uint8
	MaxBits           uint8
	ErrorProtection   bool
	LosslessCheck     uint8
	HiResOutputTiming bool
	ChannelAssignment [16]uint8
	BlockHeaderBit    int
}

func parseRestartHeader(data []byte) (RestartHeader, error) {
	// The first block declares both a block header and a restart header in
	// its first two bits. The restart CRC covers the fields after those bits.
	const start = 2
	r := bitReader{
		data: data,
		pos:  start,
	}
	sync := uint16(r.read(14))
	if sync != restartSyncA && sync != restartSyncB && sync != restartSyncC {
		return RestartHeader{}, fmt.Errorf("%w: restart sync %#x", ErrUnsupported, sync)
	}
	header := RestartHeader{
		SyncWord:         sync,
		OutputTiming:     uint16(r.read(16)),
		MinChannel:       uint8(r.read(4)),
		MaxChannel:       uint8(r.read(4)),
		MaxMatrixChannel: uint8(r.read(4)),
		DitherShift:      uint8(r.read(4)),
		DitherSeed:       r.read(23),
		MaxShift:         uint8(r.read(4)),
		MaxLSBs:          uint8(r.read(5)),
		MaxBits:          uint8(r.read(5)),
	}
	maxBitsRepeat := uint8(r.read(5))
	header.ErrorProtection = r.read(1) != 0
	header.LosslessCheck = uint8(r.read(8))
	header.HiResOutputTiming = r.read(1) != 0
	r.read(15) // Reserved bits and optional heavy DRC fields.
	if r.short {
		return RestartHeader{}, fmt.Errorf("%w: short restart header", ErrMalformed)
	}
	// Restart syntax A needs two spare slots above its matrix channels
	// for the noise inputs to the lossless matrix.
	if header.MinChannel > header.MaxChannel+1 || header.MaxChannel > header.MaxMatrixChannel ||
		sync == restartSyncA && header.MaxMatrixChannel > 13 || header.MaxBits != maxBitsRepeat {
		return RestartHeader{}, fmt.Errorf("%w: invalid restart channel range or bit depth", ErrMalformed)
	}
	var seen uint16
	for i := uint8(0); i <= header.MaxMatrixChannel; i++ {
		channel := uint8(r.read(6))
		bit := uint16(1) << channel
		if channel > header.MaxMatrixChannel || seen&bit != 0 {
			return RestartHeader{}, fmt.Errorf("%w: invalid restart channel assignment", ErrMalformed)
		}
		seen |= bit
		header.ChannelAssignment[i] = channel
	}
	end := r.pos
	expected := uint8(r.read(8))
	if r.short {
		return RestartHeader{}, fmt.Errorf("%w: short restart channel assignment or checksum", ErrMalformed)
	}
	if checksumRestart(data, start, end) != expected {
		return RestartHeader{}, fmt.Errorf("%w: restart header CRC", ErrMalformed)
	}
	header.BlockHeaderBit = r.pos
	return header, nil
}

type bitReader struct {
	data  []byte
	pos   int
	short bool
}

func (r *bitReader) read(width int) uint32 {
	if r.short || width > 8*len(r.data)-r.pos {
		r.short = true
		return 0
	}
	var value uint32
	for width > 0 {
		available := 8 - r.pos%8
		count := min(available, width)
		bits := r.data[r.pos/8] >> (available - count)
		value = value<<count | uint32(bits)&((1<<count)-1)
		r.pos += count
		width -= count
	}
	return value
}

func (r *bitReader) signed(width int) int32 {
	if width == 0 {
		return 0
	}
	shift := 32 - width
	return int32(r.read(width)<<shift) >> shift
}
