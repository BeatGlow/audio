package xiph

import (
	"encoding/binary"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio/media"
)

// Constants of the Vorbis I header packets, section 4.2.
const (
	vorbisIDSize    = 30
	vorbisMaxRate   = 1_048_575
	vorbisIDPrefix  = "\x01vorbis"
	vorbisSetupHead = "\x05vorbis"
)

// VorbisID is what the stream takes from the identification header.
type VorbisID struct {
	Channels, Rate int
	Short, Long    int // Block sizes, in samples.
}

// ParseVorbisID validates the identification header of section 4.2.2.
func ParseVorbisID(p []byte) (VorbisID, bool) {
	if len(p) != vorbisIDSize || string(p[:len(vorbisIDPrefix)]) != vorbisIDPrefix ||
		binary.LittleEndian.Uint32(p[7:11]) != 0 || p[11] == 0 || p[29]&1 == 0 {
		return VorbisID{}, false
	}
	short, long := p[28]&15, p[28]>>4
	if short < 6 || long > 13 || short > long {
		return VorbisID{}, false
	}
	rate := binary.LittleEndian.Uint32(p[12:16])
	if rate == 0 || rate > vorbisMaxRate {
		return VorbisID{}, false
	}
	return VorbisID{Channels: int(p[11]), Rate: int(rate), Short: 1 << short, Long: 1 << long}, true
}

// VorbisTimer measures Vorbis packets by their block size, which the mode of
// each selects. A packet outputs the second half of the window before it and
// the first half of its own, so its length is a quarter of each block size
// added. The first packet has no window before it and outputs nothing.
type VorbisTimer struct {
	short, long int
	modes       []bool // Block flag of each mode: true for the long block.
	modeBits    int
	prev        int // Block size of the packet before, or zero.
}

// NewVorbisTimer returns a timer for the stream with the three Vorbis headers
// in Xiph lacing.
func NewVorbisTimer(config []byte) (*VorbisTimer, error) {
	headers, err := Unlace(config, 3)
	if err != nil {
		return nil, errVorbisSetup
	}
	id, ok := ParseVorbisID(headers[0])
	if !ok {
		return nil, errVorbisSetup
	}
	modes, err := ParseVorbisModes(headers[2], id.Channels)
	if err != nil {
		return nil, err
	}
	return &VorbisTimer{short: id.Short, long: id.Long, modes: modes, modeBits: bits.Len(uint(len(modes) - 1))}, nil
}

// Restart forgets the packet before the next one, as at the start of a stream.
func (t *VorbisTimer) Restart() { t.prev = 0 }

// Next returns the length in frames of the next packet. It reports false for
// an empty packet, a header packet or one with an unknown mode.
func (t *VorbisTimer) Next(p []byte) (int64, bool) {
	if len(p) == 0 || p[0]&1 != 0 {
		return 0, false // Empty, or a header packet.
	}
	mode := 0
	for i := range t.modeBits {
		bit := i + 1
		if bit/8 >= len(p) {
			return 0, false
		}
		mode |= int(p[bit/8]>>(bit%8)&1) << i
	}
	if mode >= len(t.modes) {
		return 0, false
	}
	size := t.short
	if t.modes[mode] {
		size = t.long
	}
	var n int64
	if t.prev != 0 {
		n = int64(t.prev/4 + size/4)
	}
	t.prev = size
	return n, true
}

// bitReader reads Vorbis bit fields, least significant bit first.
type bitReader struct {
	data []byte
	pos  uint64
	bad  bool
}

func (b *bitReader) read(n uint) uint32 {
	var v uint32
	for i := range n {
		byteIndex := b.pos >> 3
		if byteIndex >= uint64(len(b.data)) {
			b.bad = true
			return 0
		}
		v |= uint32(b.data[byteIndex]>>(b.pos&7)&1) << i
		b.pos++
	}
	return v
}

func (b *bitReader) skip(n uint64) {
	b.pos += n
	if b.pos > uint64(len(b.data))*8 {
		b.bad = true
	}
}

var errVorbisSetup = media.Corruptf("invalid Vorbis setup header")

// ParseVorbisModes reads the setup header of section 4.2.4 as far as the
// modes, which come last, and returns the block flag of each. Everything
// before them is skipped without being kept.
func ParseVorbisModes(setup []byte, channels int) ([]bool, error) {
	if len(setup) < len(vorbisSetupHead) || string(setup[:len(vorbisSetupHead)]) != vorbisSetupHead {
		return nil, errVorbisSetup
	}
	r := &bitReader{data: setup, pos: uint64(len(vorbisSetupHead)) * 8}

	// Codebooks, section 3.2.1.
	for range r.read(8) + 1 {
		if r.read(24) != 0x564342 {
			return nil, errVorbisSetup
		}
		dim, entries := uint64(r.read(16)), uint64(r.read(24))
		if r.bad || dim == 0 {
			return nil, errVorbisSetup
		}
		if r.read(1) != 0 { // Ordered.
			r.read(5)
			for cur := uint64(0); cur < entries && !r.bad; {
				cur += uint64(r.read(uint(bits.Len64(entries - cur))))
			}
		} else {
			sparse := r.read(1) != 0
			for range entries {
				if r.bad {
					return nil, errVorbisSetup
				}
				if !sparse || r.read(1) != 0 {
					r.read(5)
				}
			}
		}
		switch lookup := r.read(4); lookup {
		case 0:
		case 1, 2:
			r.read(32)
			r.read(32)
			valueBits := uint64(r.read(4)) + 1
			r.read(1)
			values := entries * dim
			if lookup == 1 {
				values = lookupValues(entries, dim)
			}
			r.skip(values * valueBits)
		default:
			return nil, errVorbisSetup
		}
		if r.bad {
			return nil, errVorbisSetup
		}
	}

	// Time domain transforms, section 4.2.4 step 2. They hold placeholders.
	for range r.read(6) + 1 {
		r.read(16)
	}

	// Floors, section 4.2.4 step 3.
	for range r.read(6) + 1 {
		switch r.read(16) {
		case 0:
			r.skip(8 + 16 + 16 + 6 + 8)
			r.skip(8 * (uint64(r.read(4)) + 1))
		case 1:
			parts := r.read(5)
			classes := make([]uint32, parts)
			maxClass := -1
			for i := range classes {
				classes[i] = r.read(4)
				maxClass = max(maxClass, int(classes[i]))
			}
			dims := make([]uint32, maxClass+1)
			for c := range dims {
				dims[c] = r.read(3) + 1
				sub := r.read(2)
				if sub != 0 {
					r.read(8)
				}
				r.skip(8 << sub)
			}
			r.read(2)
			rangeBits := uint(r.read(4))
			for _, c := range classes {
				r.skip(uint64(dims[c]) * uint64(rangeBits))
			}
		default:
			return nil, errVorbisSetup
		}
		if r.bad {
			return nil, errVorbisSetup
		}
	}

	// Residues, section 4.2.4 step 4.
	for range r.read(6) + 1 {
		if r.read(16) > 2 {
			return nil, errVorbisSetup
		}
		r.read(24)
		r.read(24)
		r.read(24)
		classes := r.read(6) + 1
		r.read(8)
		cascade := make([]uint32, classes)
		for i := range cascade {
			low := r.read(3)
			var high uint32
			if r.read(1) != 0 {
				high = r.read(5)
			}
			cascade[i] = high<<3 | low
		}
		for _, c := range cascade {
			r.skip(8 * uint64(bits.OnesCount32(c)))
		}
		if r.bad {
			return nil, errVorbisSetup
		}
	}

	// Mappings, section 4.2.4 step 5.
	couplingBits := uint(bits.Len(uint(channels - 1)))
	for range r.read(6) + 1 {
		if r.read(16) != 0 {
			return nil, errVorbisSetup
		}
		submaps := uint32(1)
		if r.read(1) != 0 {
			submaps = r.read(4) + 1
		}
		if r.read(1) != 0 {
			steps := uint64(r.read(8)) + 1
			r.skip(steps * 2 * uint64(couplingBits))
		}
		r.read(2)
		if submaps > 1 {
			r.skip(4 * uint64(channels))
		}
		r.skip(24 * uint64(submaps))
		if r.bad {
			return nil, errVorbisSetup
		}
	}

	// Modes, section 4.2.4 step 6.
	count := r.read(6) + 1
	modes := make([]bool, count)
	for i := range modes {
		modes[i] = r.read(1) != 0
		r.read(16)
		r.read(16)
		r.read(8)
	}
	if r.read(1) == 0 || r.bad {
		return nil, errVorbisSetup
	}
	return modes, nil
}

// lookupValues is the number of values a codebook of lookup type 1 stores: the
// greatest integer whose power of the dimension fits the entry count.
func lookupValues(entries, dim uint64) uint64 {
	if dim == 1 {
		return entries
	}
	r := uint64(math.Pow(float64(entries), 1/float64(dim)))
	for powFits(r+1, dim, entries) {
		r++
	}
	for r > 0 && !powFits(r, dim, entries) {
		r--
	}
	return r
}

// powFits reports whether r to the power dim is at most limit.
func powFits(r, dim, limit uint64) bool {
	v := uint64(1)
	for range dim {
		v *= r
		if v > limit {
			return false
		}
		if v <= 1 {
			return true
		}
	}
	return true
}
