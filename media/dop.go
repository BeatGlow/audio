package media

import (
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

// DoPReader packs DSD into interleaved little-endian 24-bit DoP 1.1 words.
// It borrows the source. Send these words only to a DoP-capable, bit-perfect
// transport, without gain changes, mixing or resampling.
type DoPReader struct {
	input                DSDSource
	format               audio.Format
	remaining            int64
	endBits              uint
	marker               byte
	raw, packed, pending []byte
	terminal             error
}

// NewDoPReader exposes the source's DSD as a DoP carrier at one sixteenth of
// its one-bit rate. The last word is completed with DSD silence if needed.
func NewDoPReader(source DSDSource) (*DoPReader, error) {
	if source == nil {
		return nil, fmt.Errorf("%w: missing DoP source", audio.ErrFormat)
	}
	dsd := source.DSDFormat()
	format := audio.Format{RateHz: dsd.RateHz / 16, Layout: dsd.Layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	if err := audio.ValidateFormat[int32](format); err != nil {
		return nil, err
	}
	channels := len(format.Layout)
	if dsd.RateHz%16 != 0 || dsd.SampleCount < 0 || channels > math.MaxInt/(1024*3) {
		return nil, fmt.Errorf("%w: invalid DoP source geometry", audio.ErrFormat)
	}
	bytes := dsd.SampleCount / 8
	if dsd.SampleCount%8 != 0 {
		bytes++
	}
	if bytes > math.MaxInt64/int64(channels) {
		return nil, fmt.Errorf("%w: DoP source extent overflows", audio.ErrFormat)
	}
	return &DoPReader{
		input: source, format: format.Clone(), remaining: bytes * int64(channels),
		endBits: uint(dsd.SampleCount % 8), marker: 0x05,
		raw: make([]byte, 1024*2*channels), packed: make([]byte, 1024*3*channels),
	}, nil
}

// PCMFormat describes the integer carrier, including its exact device rate.
func (r *DoPReader) PCMFormat() audio.Format { return r.format.Clone() }

// Read implements [io.Reader]. It fills p with the DoP words described by
// [DoPReader.PCMFormat], 3 bytes per channel in each frame, and returns
// [io.EOF] after the last word. A read error from the source is returned
// after the words already buffered, and again on every later call.
func (r *DoPReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.pending) == 0 {
		if r.terminal != nil {
			return 0, r.terminal
		}
		if r.remaining == 0 {
			return 0, io.EOF
		}
		if err := r.refill(); err != nil {
			r.terminal = err
			return 0, err
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *DoPReader) refill() error {
	const silence = 0x69
	n := int(min(r.remaining, int64(len(r.raw))))
	if _, err := io.ReadFull(r.input, r.raw[:n]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read DoP source: %w", err)
	}
	r.remaining -= int64(n)
	channels := len(r.format.Layout)
	if r.remaining == 0 && r.endBits != 0 {
		mask := byte(0xff << (8 - r.endBits))
		for i := range r.raw[n-channels : n] {
			pos := n - channels + i
			r.raw[pos] = r.raw[pos]&mask | silence&^mask
		}
	}
	if n%(2*channels) != 0 {
		for i := range r.raw[n : n+channels] {
			r.raw[n+i] = silence
		}
		n += channels
	}
	for frame := range n / (2 * channels) {
		for ch := range channels {
			index := 2*frame*channels + ch
			out := 3 * (frame*channels + ch)
			r.packed[out], r.packed[out+1], r.packed[out+2] = r.raw[index+channels], r.raw[index], r.marker
		}
		r.marker ^= 0xff
	}
	r.pending = r.packed[:n/2*3]
	return nil
}
