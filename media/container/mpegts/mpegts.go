package mpegts

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/media"
)

// Name is the registered container name.
const Name = "mpegts"

// Transport stream packet geometry. A BDAV (M2TS) packet is a 188-byte
// transport packet behind a 4-byte TP_extra_header.
const (
	packetSize   = 188
	m2tsPrefix   = 4
	m2tsSize     = packetSize + m2tsPrefix
	syncByte     = 0x47
	probeWindow  = 64 << 10
	probePackets = 5 // Consecutive sync bytes that identify a stream.
	probeMinimum = 3 // The same, when the input ends sooner.
)

// Container reads MPEG-2 transport streams.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	for _, codec := range []media.CodecID{CodecAAC, CodecMP3, CodecAC3, CodecEAC3} {
		media.RegisterMapping(mapping{codec: codec})
	}
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".ts", ".m2ts", ".mts"} }

// geometry is where the packets of a stream sit in a byte window.
type geometry struct {
	start  int // Offset of the first packet, with its prefix.
	stride int // 188 or 192.
	sync   int // Offset of the sync byte within a packet: 0 or 4.
}

// findSync looks for the packet grid of a transport stream in the head of an
// input: a sync byte, 0x47, at a packet's distance for five packets in a row
// (three, when the data ends first, which atEnd says), as clause 2.4.3.2 of
// ISO/IEC 13818-1 has it. The first packet must start within the first 192
// bytes, so that a capture cut mid-packet is still found, and a stray run
// deeper in other data is not mistaken for a stream.
func findSync(b []byte, atEnd bool) (geometry, bool) {
	for i := 0; i < len(b) && i < m2tsSize+m2tsPrefix; i++ {
		if b[i] != syncByte {
			continue
		}
		for _, g := range [...]geometry{{stride: packetSize}, {stride: m2tsSize, sync: m2tsPrefix}} {
			g.start = i - g.sync
			if g.start < 0 {
				continue
			}
			n := 0
			for pos := i; pos < len(b) && b[pos] == syncByte; pos += g.stride {
				if n++; n == probePackets {
					return g, true
				}
			}
			if i+n*g.stride >= len(b) && n >= probeMinimum && atEnd {
				return g, true
			}
		}
	}
	return geometry{}, false
}

// Probe implements media.DemuxContainer. It accepts an input whose first
// 64 KiB hold a run of sync bytes at the packet stride, and reads nothing else.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	if size < probeMinimum*packetSize {
		return false, nil
	}
	buf := make([]byte, min(size, probeWindow))
	if n, err := r.ReadAt(buf, 0); n != len(buf) {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return false, fmt.Errorf("mpegts: %w", err)
	}
	_, ok := findSync(buf, size <= probeWindow)
	return ok, nil
}

func errorf(format string, args ...any) error {
	return fmt.Errorf("mpegts: "+format, args...)
}
