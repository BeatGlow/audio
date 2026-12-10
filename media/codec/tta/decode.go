package tta

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

var errFrame = media.Corruptf("damaged frame")

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if s.Codec != ID {
		return nil, fmt.Errorf("tta: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	h, err := parseHeader(s.Config)
	if err != nil {
		return nil, err
	}
	if len(s.Config) != headerSize {
		return nil, fmt.Errorf("tta: %w: configuration of %d bytes", audio.ErrFormat, len(s.Config))
	}
	d := &decoder{ctx: ctx, h: h, bytes: h.Bits / 8, frameLen: h.frameSamples()}
	d.ch = make([]channel, h.Channels)
	d.planes = make(audio.Buffer[int32], h.Channels)
	d.vals = make([]int32, h.Channels)
	d.format = pcmFormat(h)
	return d, nil
}

type decoder struct {
	ctx      context.Context
	h        header
	bytes    int
	frameLen int
	format   audio.Format
	ch       []channel
	planes   audio.Buffer[int32]
	vals     []int32
	br       bitReader
}

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }
func (d *decoder) Reset() error            { return nil }
func (d *decoder) Close() error            { return nil }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }

// frameSamples is the number of sample frames in the packet.
func (d *decoder) frameSamples(p media.Packet) (int, error) {
	n := d.frameLen
	switch {
	case d.h.Samples > 0 && p.PTS != media.NoTime && p.PTS >= 0:
		// The container's time can be rounded, but never by half a frame.
		index := (p.PTS + int64(d.frameLen)/2) / int64(d.frameLen)
		rest := int64(d.h.Samples) - index*int64(d.frameLen)
		if rest < 1 {
			return 0, fmt.Errorf("tta: %w: frame at %d lies beyond the stream", errFrame, p.PTS)
		}
		n = int(min(rest, int64(d.frameLen)))
	case p.Duration >= 1 && p.Duration <= int64(d.frameLen):
		n = int(p.Duration)
	}
	return n, nil
}

// Decode implements media.PacketDecoder. The packet is a frame and its CRC.
func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if len(p.Data) < 5 {
		return fmt.Errorf("tta: %w: frame of %d bytes", errFrame, len(p.Data))
	}
	body, sum := p.Data[:len(p.Data)-4], binary.LittleEndian.Uint32(p.Data[len(p.Data)-4:])
	if crc32.ChecksumIEEE(body) != sum {
		return fmt.Errorf("tta: %w: CRC mismatch", errFrame)
	}
	n, err := d.frameSamples(p)
	if err != nil {
		return err
	}
	rows, err := d.decodeFrame(body, n, false)
	if err != nil && !errors.Is(err, errCode) {
		// A container can give a wrong length for a frame, such as a
		// Matroska block with a rounded duration or a header with a
		// rounded total. The bit stream still ends where the frame does.
		rows, err = d.decodeFrame(body, d.frameLen, true)
	}
	if err != nil {
		return err
	}
	for c := range d.planes {
		d.planes[c] = d.planes[c][:rows]
	}
	return emit(d.planes)
}

// errCode marks a code that no frame has, which a different length does not
// explain.
var errCode = errors.New("invalid code")

// decodeFrame decodes up to n sample frames of a frame's bit stream and
// returns how many it decoded. Unless auto is set, the bit stream must end
// with the n-th. With auto, it returns the largest count that ends the
// stream in its last byte.
func (d *decoder) decodeFrame(body []byte, n int, auto bool) (int, error) {
	nch := len(d.ch)
	for c := range d.planes {
		if cap(d.planes[c]) < d.frameLen {
			d.planes[c] = make([]int32, d.frameLen)
		}
		d.planes[c] = d.planes[c][:n]
		d.ch[c].init(d.bytes)
	}
	br := &d.br
	br.reset(body)
	shift := predictorShift(d.bytes)
	v := d.vals
	rows, best := 0, 0
	// The bit reader's state lives in locals for the loop. The slow paths
	// store it back and call the methods.
	cache, nb, pos := br.cache, br.n, br.pos
	for i := range n {
		for c := range d.ch {
			st := &d.ch[c]
			r := &st.rice
			// The run of ones.
			if nb < 32 {
				if pos+8 <= len(body) {
					cache |= binary.LittleEndian.Uint64(body[pos:]) << nb
					pos += int((63 - nb) >> 3)
					nb |= 56
				} else {
					br.cache, br.n, br.pos = cache, nb, pos
					br.fill()
					cache, nb, pos = br.cache, br.n, br.pos
				}
			}
			var unary uint32
			if ones := uint(bits.TrailingZeros64(^cache)); ones < nb {
				cache >>= ones + 1
				nb -= ones + 1
				unary = uint32(ones)
			} else {
				br.cache, br.n, br.pos = cache, nb, pos
				unary = br.unarySlow()
				cache, nb, pos = br.cache, br.n, br.pos
			}
			escape := unary != 0
			k := r.k0
			if escape {
				unary--
				k = r.k1
				if unary > 0x7fffffff>>k {
					return 0, fmt.Errorf("tta: %w: %w", errFrame, errCode)
				}
			}
			// The low bits of the value.
			if nb < uint(k) {
				br.cache, br.n, br.pos = cache, nb, pos
				br.fill()
				cache, nb, pos = br.cache, br.n, br.pos
				if nb < uint(k) {
					br.over = true
					cache, nb, k = 0, 0, 0
				}
			}
			low := uint32(cache & (1<<k - 1))
			cache >>= k
			nb -= uint(k)
			var value uint32
			if !escape {
				value = low
			} else {
				value = unary<<k + low
				r.sum1 += value - r.sum1>>4
				r.k1 = adapt(r.k1, r.sum1)
				value += 1 << r.k0
			}
			r.sum0 += value - r.sum0>>4
			r.k0 = adapt(r.k0, r.sum0)
			x := st.flt.decode(unfold(value))
			x += pred(st.last, shift)
			st.last = x
			v[c] = x
		}
		if br.over {
			break
		}
		if nch == 1 {
			d.planes[0][i] = v[0]
		} else {
			last := v[nch-1] + v[nch-2]/2
			d.planes[nch-1][i] = last
			for c := nch - 2; c >= 0; c-- {
				last -= v[c]
				d.planes[c][i] = last
			}
		}
		rows++
		if auto && (pos*8-int(nb)+7)/8 == len(body) {
			best = rows
		}
	}
	br.cache, br.n, br.pos = cache, nb, pos
	if auto {
		if best == 0 {
			return 0, fmt.Errorf("tta: %w: no length fits the bit stream", errFrame)
		}
		return best, nil
	}
	if br.over {
		return 0, fmt.Errorf("tta: %w: the bit stream ends early", errFrame)
	}
	if (br.consumed()+7)/8 != len(body) {
		return 0, fmt.Errorf("tta: %w: the bit stream has %d bytes, %d used", errFrame, len(body), (br.consumed()+7)/8)
	}
	return rows, nil
}
