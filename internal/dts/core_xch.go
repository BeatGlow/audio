package dts

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

const coreXChSync = 0x5a5a5a5a

// Table 6-17 locates XCh by an aligned sync word whose declared length
// reaches the end of the Core frame. Legacy streams omit the length bias.
func findCoreXCh(frame []byte) (int, error) {
	for off := (len(frame) - 6) &^ 3; off >= max(16, len(frame)-1024); off -= 4 {
		if binary.BigEndian.Uint32(frame[off:]) != coreXChSync {
			continue
		}
		size := int(binary.BigEndian.Uint16(frame[off+4:]) >> 6)
		if size >= 95 && (len(frame)-off == size+1 || len(frame)-off == size) {
			return off, nil
		}
	}
	return 0, fmt.Errorf("%w: missing DTS Core XCh sync or mismatched extent", ErrInvalid)
}

func (c *coreCoding) readXChHeader(f Frame) error {
	r := bitsIn(f.Core[f.coreXCh:])
	r.skip(32 + 10)
	mode, channels := r.read(4), int(r.read(3))+1
	if r.err != nil {
		return r.err
	}
	if mode != 1 || channels != 1 {
		return fmt.Errorf("%w: DTS Core XCh channel arrangement %d with %d channels", ErrUnsupported, mode, channels)
	}
	c.planes[c.channels] = slices.Index(f.Fmt.Layout, pcmformat.BackCenter)
	if c.planes[c.channels] == -1 {
		return fmt.Errorf("%w: DTS Core XCh layout omits center surround", ErrInvalid)
	}
	if err := readCoreChannelCoding(&r, c.channel[c.channels:c.channels+1]); err != nil {
		return fmt.Errorf("DTS Core XCh: %w", err)
	}
	c.xch = r
	return nil
}

func restoreCoreXChFloat(layout pcmformat.ChannelLayout, planes [][]float32) {
	center := planes[slices.Index(layout, pcmformat.BackCenter)]
	for _, channel := range []pcmformat.Channel{pcmformat.SideLeft, pcmformat.SideRight} {
		surround := planes[slices.Index(layout, channel)]
		for i, sample := range center {
			surround[i] -= sample * (23170.0 / 32768)
		}
	}
}
