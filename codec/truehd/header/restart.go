// BeatGlow port from truehdd's truehd crate. See internal/truehd/LICENSE.md and internal/truehd/UPSTREAM.md.

package header

import "fmt"

const (
	RestartSyncA = 0x31ea
	RestartSyncB = 0x31eb
	RestartSyncC = 0x31ec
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
	r := BitReader{
		Data:     data,
		Position: start,
	}
	sync := uint16(r.Read(14))
	if sync != RestartSyncA && sync != RestartSyncB && sync != RestartSyncC {
		return RestartHeader{}, fmt.Errorf("%w: restart sync %#x", ErrUnsupported, sync)
	}
	header := RestartHeader{
		SyncWord:         sync,
		OutputTiming:     uint16(r.Read(16)),
		MinChannel:       uint8(r.Read(4)),
		MaxChannel:       uint8(r.Read(4)),
		MaxMatrixChannel: uint8(r.Read(4)),
		DitherShift:      uint8(r.Read(4)),
		DitherSeed:       r.Read(23),
		MaxShift:         uint8(r.Read(4)),
		MaxLSBs:          uint8(r.Read(5)),
		MaxBits:          uint8(r.Read(5)),
	}
	maxBitsRepeat := uint8(r.Read(5))
	header.ErrorProtection = r.Read(1) != 0
	header.LosslessCheck = uint8(r.Read(8))
	header.HiResOutputTiming = r.Read(1) != 0
	r.Read(15) // Reserved bits and optional heavy DRC fields.
	if r.Short {
		return RestartHeader{}, fmt.Errorf("%w: short restart header", ErrMalformed)
	}
	// Restart syntax A needs two spare slots above its matrix channels
	// for the noise inputs to the lossless matrix.
	if header.MinChannel > header.MaxChannel+1 || header.MaxChannel > header.MaxMatrixChannel ||
		sync == RestartSyncA && header.MaxMatrixChannel > 13 || header.MaxBits != maxBitsRepeat {
		return RestartHeader{}, fmt.Errorf("%w: invalid restart channel range or bit depth", ErrMalformed)
	}
	var seen uint16
	for i := uint8(0); i <= header.MaxMatrixChannel; i++ {
		channel := uint8(r.Read(6))
		bit := uint16(1) << channel
		if channel > header.MaxMatrixChannel || seen&bit != 0 {
			return RestartHeader{}, fmt.Errorf("%w: invalid restart channel assignment", ErrMalformed)
		}
		seen |= bit
		header.ChannelAssignment[i] = channel
	}
	end := r.Position
	expected := uint8(r.Read(8))
	if r.Short {
		return RestartHeader{}, fmt.Errorf("%w: short restart channel assignment or checksum", ErrMalformed)
	}
	if checksumRestart(data, start, end) != expected {
		return RestartHeader{}, fmt.Errorf("%w: restart header CRC", ErrMalformed)
	}
	header.BlockHeaderBit = r.Position
	return header, nil
}

// BitReader reads the TrueHD restart and coded block bit fields.
type BitReader struct {
	Data     []byte
	Position int
	Short    bool
}

// Read reads an unsigned field and marks a short payload.
func (r *BitReader) Read(width int) uint32 {
	if r.Short || width < 0 || width > 32 || r.Position < 0 || width > 8*len(r.Data)-r.Position {
		r.Short = true
		return 0
	}
	var value uint32
	for width > 0 {
		available := 8 - r.Position%8
		count := min(available, width)
		bits := r.Data[r.Position/8] >> (available - count)
		value = value<<count | uint32(bits)&((1<<count)-1)
		r.Position += count
		width -= count
	}
	return value
}

// Signed reads a two's complement field.
func (r *BitReader) Signed(width int) int32 {
	if width <= 0 || width > 32 {
		if width != 0 {
			r.Short = true
		}
		return 0
	}
	shift := 32 - width
	return int32(r.Read(width)<<shift) >> shift
}
