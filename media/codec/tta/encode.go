package tta

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// NewEncoder implements media.EncodeCodec. The input is signed 8-, 16- or
// 24-bit PCM with one to eight channels.
func (Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	bits, channels := pcm.Encoding.Bits, len(pcm.Layout)
	if pcm.Encoding.Kind != audio.SignedPCM || (bits != 8 && bits != 16 && bits != 24) ||
		channels < 1 || channels > maxChannels || pcm.RateHz < 1 || pcm.RateHz > maxRate {
		return nil, fmt.Errorf("tta: %w: TTA1 takes 8-, 16- or 24-bit signed PCM with 1 to %d channels at up to %d Hz",
			audio.ErrFormat, maxChannels, maxRate)
	}
	if o.FramesKnown && (o.Frames < 0 || o.Frames > math.MaxUint32) {
		return nil, fmt.Errorf("%w: TTA1 holds at most %d sample frames", media.ErrFrameCount, uint32(math.MaxUint32))
	}
	h := header{Channels: channels, Bits: bits, Rate: pcm.RateHz}
	if o.FramesKnown {
		h.Samples = uint32(o.Frames)
	}
	e := &encoder{
		h: h, known: o.FramesKnown, order: storedOrder(pcm.Layout), bytes: bits / 8, frameLen: h.frameSamples(),
		limit: int32(1)<<(bits-1) - 1,
	}
	e.ch = make([]channel, channels)
	e.pending = audio.NewBuffer[int32](channels, e.frameLen)
	e.vals = make([]int32, channels)
	e.bw.out = make([]byte, 0, e.frameLen*channels*(e.bytes+1)+16)
	e.format = audio.Format{RateHz: pcm.RateHz, Layout: defaultLayout(channels), Encoding: pcm.Encoding}
	return e, nil
}

// storedOrder gives, for each stored channel, the input plane that holds
// it. A layout that is a permutation of the WAVE order for its channel count
// is reordered into it; any other layout is stored as given.
func storedOrder(layout audio.Layout) []int {
	order := make([]int, len(layout))
	seen := make([]bool, len(layout))
	for c, speaker := range defaultLayout(len(layout)) {
		at := slices.Index(layout, speaker)
		if at < 0 && len(layout) == 1 {
			at = 0
		}
		if at < 0 || seen[at] {
			for i := range order {
				order[i] = i
			}
			return order
		}
		seen[at] = true
		order[c] = at
	}
	return order
}

type encoder struct {
	h        header
	known    bool
	order    []int
	bytes    int
	frameLen int
	limit    int32
	format   audio.Format

	pending  audio.Buffer[int32]
	buffered int
	frames   int64
	flushed  bool

	ch   []channel
	vals []int32
	bw   bitWriter
}

var _ media.PacketEncoder = (*encoder)(nil)

func (e *encoder) Stream() media.Stream {
	h := e.h
	frames := media.NoTime
	if e.flushed {
		h.Samples = uint32(e.frames)
		frames = e.frames
	} else if e.known {
		frames = int64(h.Samples)
	}
	return media.Stream{
		Codec:    ID,
		Config:   h.Append(nil),
		Format:   e.format.Clone(),
		TimeBase: e.h.Rate,
		Frames:   frames,
	}
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.flushed {
		return fmt.Errorf("tta: encode after flush")
	}
	in, ok := pcm.(audio.Buffer[int32])
	if !ok || len(in) != len(e.order) {
		return fmt.Errorf("tta: %w: the encoder takes %d planes of int32", audio.ErrFormat, len(e.order))
	}
	total := int64(in.Frames())
	have := e.frames + int64(e.buffered) + total
	if have > math.MaxUint32 || e.known && have > int64(e.h.Samples) {
		return fmt.Errorf("%w: more sample frames than declared", media.ErrFrameCount)
	}
	for _, plane := range in {
		for _, v := range plane {
			if v > e.limit || v < -e.limit-1 {
				return fmt.Errorf("tta: %w: sample %d does not fit %d bits", audio.ErrFormat, v, e.h.Bits)
			}
		}
	}
	for done := 0; done < int(total); {
		count := min(e.frameLen-e.buffered, int(total)-done)
		for c, src := range e.order {
			copy(e.pending[c][e.buffered:], in[src][done:done+count])
		}
		e.buffered += count
		done += count
		if e.buffered == e.frameLen {
			if err := e.emit(emit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Flush encodes the short last frame, if any.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.flushed {
		return nil
	}
	if e.buffered != 0 {
		if err := e.emit(emit); err != nil {
			return err
		}
	}
	if e.known && e.frames != int64(e.h.Samples) {
		return fmt.Errorf("%w: wrote %d sample frames, declared %d", media.ErrFrameCount, e.frames, e.h.Samples)
	}
	e.flushed = true
	return nil
}

func (e *encoder) emit(emit func(media.Packet) error) error {
	n := e.buffered
	p := media.Packet{
		Data:     e.encodeFrame(n),
		PTS:      e.frames,
		Duration: int64(n),
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	e.frames += int64(n)
	e.buffered = 0
	return emit(p)
}

// encodeFrame codes n sample frames of the pending planes and appends the
// CRC.
func (e *encoder) encodeFrame(n int) []byte {
	nch := len(e.ch)
	for c := range e.ch {
		e.ch[c].init(e.bytes)
	}
	e.bw.reset(e.bw.out[:0])
	bw := &e.bw
	shift := predictorShift(e.bytes)
	v := e.vals
	for i := range n {
		if nch == 1 {
			v[0] = e.pending[0][i]
		} else {
			for c := 0; c < nch-1; c++ {
				v[c] = e.pending[c+1][i] - e.pending[c][i]
			}
			v[nch-1] = e.pending[nch-1][i] - v[nch-2]/2
		}
		for c := range e.ch {
			st := &e.ch[c]
			x := v[c]
			res := st.flt.encode(x - pred(st.last, shift))
			st.last = x
			u := fold(res)
			r := &st.rice
			if u < 1<<r.k0 {
				bw.put(u<<1, uint(r.k0)+1)
				r.sum0 += u - r.sum0>>4
				r.k0 = adapt(r.k0, r.sum0)
				continue
			}
			w := u - 1<<r.k0
			bw.ones(w>>r.k1 + 1)
			bw.put(w&(1<<r.k1-1), uint(r.k1))
			r.sum1 += w - r.sum1>>4
			r.k1 = adapt(r.k1, r.sum1)
			r.sum0 += u - r.sum0>>4
			r.k0 = adapt(r.k0, r.sum0)
		}
	}
	out := bw.finish()
	return binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(out))
}
