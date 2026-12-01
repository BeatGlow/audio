package heaac

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio/codec/aac/config"
)

// The PS payload syntax is defined by ISO/IEC 14496-3, Tables 8.9-8.14.
// There can be four transmitted parameter sets. The slots after the
// last set retain the coefficients at its endpoint.
const (
	psMaxEnvelopes = 4
	psMaxBands     = 34
)

type psHeader struct {
	iid, icc, extension bool
	iidMode, iccMode    int
}

type psParameters struct {
	iid, icc, ipd, opd [psMaxBands]int
}

type psFrame struct {
	header psHeader
	count  int
	end    [psMaxEnvelopes]int // exclusive QMF slot index
	values [psMaxEnvelopes]psParameters
	phase  bool
}

type psDecoder struct {
	frame        psFrame
	configured   bool
	ready        bool
	lastFrame    bool
	old          psParameters
	inputHistory [6][5]complex128
	mix          psMixState
	decor        psDecorrelator
}

func newPSDecoder() *psDecoder {
	return &psDecoder{}
}

var (
	psParameterCount = [...]int{10, 20, 34, 10, 20, 34}
	psPhaseCount     = [...]int{5, 11, 17, 5, 11, 17}
	psEnvelopeCount  = [2][4]int{{0, 1, 2, 4}, {1, 2, 3, 4}}
)

func (p *psDecoder) parse(b *config.Bits, bitsLeft int) error {
	if b.Err != nil {
		return b.Err
	}
	start := b.Position()
	f := psFrame{header: p.frame.header}
	headerPresent := b.Uint(1) != 0
	if headerPresent {
		f.header.iid = b.Uint(1) != 0
		f.header.iidMode = 0
		if f.header.iid {
			f.header.iidMode = b.Uint(3)
		}
		f.header.icc = b.Uint(1) != 0
		f.header.iccMode = 0
		if f.header.icc {
			f.header.iccMode = b.Uint(3)
		}
		f.header.extension = b.Uint(1) != 0
	}
	if f.header.iidMode >= len(psParameterCount) || f.header.iccMode >= len(psParameterCount) {
		return fmt.Errorf("%w: reserved PS parameter mode", errSBR)
	}

	frameClass := b.Uint(1)
	f.count = psEnvelopeCount[frameClass][b.Uint(2)]
	for i := range f.count {
		if frameClass == 0 {
			f.end[i] = sbrSlots * (i + 1) / f.count
		} else {
			f.end[i] = b.Uint(5) + 1
			if i != 0 && f.end[i] <= f.end[i-1] {
				return fmt.Errorf("%w: unordered PS envelope borders", errSBR)
			}
		}
	}
	// A PS decoder entered at an arbitrary access unit cannot use temporal
	// deltas until a transmitted header and an independent set arrive.
	independent := true
	previous := p.old
	iidMode := f.header.iidMode
	if !p.frame.header.iid || iidMode != p.frame.header.iidMode {
		clear(previous.iid[:])
		clear(previous.ipd[:])
		clear(previous.opd[:])
	}
	if !p.frame.header.icc || f.header.iccMode != p.frame.header.iccMode {
		clear(previous.icc[:])
	}
	if f.header.iid {
		books, limit := &psIIDCoarse, 7
		if iidMode >= 3 {
			books, limit = &psIIDFine, 15
		}
		last := &previous.iid
		for i := range f.count {
			next := &f.values[i].iid
			freq := readPSValues(b, books, next[:psParameterCount[iidMode]], last, -limit, limit)
			independent = independent && (i != 0 || freq)
			last = next
		}
	}
	if f.header.icc {
		last := &previous.icc
		for i := range f.count {
			next := &f.values[i].icc
			freq := readPSValues(b, &psICC, next[:psParameterCount[f.header.iccMode]], last, 0, 7)
			independent = independent && (i != 0 || freq)
			last = next
		}
	}
	if f.header.extension {
		phaseIndependent, err := f.readExtension(b, previous)
		if err != nil {
			return err
		}
		independent = independent && phaseIndependent
	}
	if b.Err != nil {
		return b.Err
	}
	if b.Position()-start > bitsLeft {
		return io.ErrUnexpectedEOF
	}

	if f.count > 0 {
		p.old = f.values[f.count-1]
	} else {
		// If PS supplies no new envelopes, the enabled parameters keep
		// their last values and any disabled parameters use index zero.
		f.values[0] = previous
		if !f.header.iid {
			clear(f.values[0].iid[:])
		}
		if !f.header.icc {
			clear(f.values[0].icc[:])
		}
		if !f.phase {
			clear(f.values[0].ipd[:])
			clear(f.values[0].opd[:])
		}
		p.old = f.values[0]
	}
	p.configured = p.configured || headerPresent
	p.ready = p.ready || p.configured && independent && f.count > 0
	p.frame = f
	return nil
}

func (f *psFrame) readExtension(b *config.Bits, previous psParameters) (bool, error) {
	length := b.Uint(4)
	if length == 15 {
		length += b.Uint(8)
	}
	if b.Err != nil {
		return false, b.Err
	}
	data, err := b.Reader.Take(8 * length)
	if err != nil {
		return false, err
	}
	extension := config.Bits{Reader: data}
	independent := true
	for data.Remaining() >= 8 && extension.Err == nil {
		if extension.Uint(2) != 0 { // reserved extension version
			break
		}
		f.phase = extension.Uint(1) != 0
		if f.phase {
			if !f.header.iid {
				return false, fmt.Errorf("%w: PS phase data requires IID", errSBR)
			}
			lastIPD, lastOPD := &previous.ipd, &previous.opd
			count := psPhaseCount[f.header.iidMode]
			for i := range f.count {
				next := &f.values[i]
				ipdFreq := readPSValues(&extension, &psIPD, next.ipd[:count], lastIPD, 0, 7)
				opdFreq := readPSValues(&extension, &psOPD, next.opd[:count], lastOPD, 0, 7)
				independent = independent && (i != 0 || (ipdFreq && opdFreq))
				lastIPD, lastOPD = &next.ipd, &next.opd
			}
		}
		extension.Uint(1) // reserved_ps
	}
	return independent, extension.Err
}

// readPSValues reconstructs differentially coded indices. A phase book has
// unsigned deltas and wraps the accumulated index to an eighth of a turn.
func readPSValues(
	b *config.Bits, books *[2]psHuffman, dst []int, previous *[psMaxBands]int, low, high int,
) (frequency bool) {
	time := b.Uint(1)
	book := &books[time]
	var last int
	for i := range dst {
		delta := book.read(b)
		base := last
		if time == 1 {
			base = previous[i]
		}
		value := base + delta
		if book.phase {
			value &= 7
		} else if b.Err == nil && (value < low || value > high) {
			b.Err = fmt.Errorf("%w: PS parameter index %d outside [%d, %d]", errSBR, value, low, high)
			return false
		}
		dst[i] = value
		last = value
	}
	return time == 0
}
