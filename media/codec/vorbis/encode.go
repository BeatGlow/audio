package vorbis

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag/vorbis"
)

const maxChannels = 8

// NewEncoder implements media.EncodeCodec.
func (c Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if pcm.Encoding.Kind != audio.FloatPCM || pcm.Encoding.Bits != 32 {
		return nil, fmt.Errorf("%w: Vorbis encoder requires Float32 PCM", audio.ErrFormat)
	}
	if pcm.RateHz <= 0 || uint64(pcm.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: unsupported Vorbis input sample rate %d", audio.ErrFormat, pcm.RateHz)
	}
	channels := len(pcm.Layout)
	if channels < 1 || channels > maxChannels {
		return nil, fmt.Errorf("%w: Vorbis encoder requires 1 to 8 channels", audio.ErrFormat)
	}
	layout := Layout(channels)
	order := make([]int, channels)
	for i, speaker := range layout {
		order[i] = slices.Index(pcm.Layout, speaker)
		if order[i] < 0 {
			return nil, fmt.Errorf("%w: unsupported Vorbis speaker layout %v", audio.ErrFormat, pcm.Layout)
		}
	}
	quality := c.Quality
	if !(quality >= -1 && quality <= 10) {
		return nil, fmt.Errorf("%w: Vorbis quality %g is outside -1 to 10", media.ErrUnsupportedOption, quality)
	}
	if quality == 0 {
		quality = DefaultQuality
	}
	if o.FramesKnown {
		// Even an empty stream encodes one audio packet after priming.
		if o.Frames > math.MaxInt64-blockHop {
			return nil, errFrameCount()
		}
	}
	comment, err := vorbis.EncodeVorbis(ctx, o.Metadata, vorbis.Options{Strict: o.Strict, NoArtwork: true})
	if err != nil {
		return nil, err
	}
	e := &encoder{
		order: order, pcm: make([][blockSize]float32, channels),
		packet: packetEncoder{
			channels: make([]channelSpectrum, channels),
			target:   32 * math.Exp2(quality/4),
		},
		used: blockHop, // The first block is centered on input frame zero.
	}
	e.stream = media.Stream{
		Codec:    ID,
		Config:   Config([3][]byte{identificationPacket(pcm.RateHz, channels), comment, setupPacket()}),
		Format:   audio.Format{RateHz: pcm.RateHz, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		TimeBase: pcm.RateHz,
		Frames:   media.NoTime,
		Metadata: o.Metadata,
	}
	return e, nil
}

type encoder struct {
	stream  media.Stream
	order   []int
	pcm     [][blockSize]float32
	packet  packetEncoder
	used    int
	primed  bool
	frames  int64 // Input frames accepted.
	granule int64
	flushed bool
}

var _ media.PacketEncoder = (*encoder)(nil)

func (e *encoder) Stream() media.Stream {
	s := e.stream
	s.Config = slices.Clone(s.Config)
	s.Format = s.Format.Clone()
	return s
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.flushed {
		return fmt.Errorf("media: vorbis: encode after flush")
	}
	src, ok := pcm.(audio.Buffer[float32])
	if !ok || len(src) != len(e.order) {
		return fmt.Errorf("%w: Vorbis encoder takes %d planes of float32", audio.ErrFormat, len(e.order))
	}
	frames := src.Frames()
	if int64(frames) > math.MaxInt64-e.frames {
		return errFrameCount()
	}
	for written := 0; written < frames; {
		count := min(frames-written, blockSize-e.used)
		for ch, input := range e.order {
			for i, sample := range src[input][written : written+count] {
				if math.IsNaN(float64(sample)) {
					sample = 0
				}
				e.pcm[ch][e.used+i] = min(max(sample, -1), 1)
			}
		}
		e.used += count
		if e.used == blockSize {
			granule := e.granule
			if e.primed {
				granule += blockHop
			}
			if err := e.writePacket(granule, emit); err != nil {
				return err
			}
		}
		written += count
		e.frames += int64(count)
	}
	return nil
}

// Flush encodes what the last blocks hold. The first packet establishes the
// overlap and produces no PCM, so even an empty stream gets a priming packet
// followed by a last one.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.flushed {
		return nil
	}
	e.flushed = true
	if !e.primed {
		e.padBlock()
		if err := e.writePacket(0, emit); err != nil {
			return err
		}
	}
	for e.frames-e.granule > blockHop {
		e.padBlock()
		if err := e.writePacket(e.granule+blockHop, emit); err != nil {
			return err
		}
	}
	e.padBlock()
	if err := e.writePacket(e.frames, emit); err != nil {
		return err
	}
	e.stream.Frames = e.frames
	return nil
}

func (e *encoder) padBlock() {
	for ch := range e.pcm {
		clear(e.pcm[ch][e.used:])
	}
}

func (e *encoder) writePacket(granule int64, emit func(media.Packet) error) error {
	data := e.packet.encode(e.pcm)
	p := media.Packet{Data: data, End: granule, Sync: true, Offset: -1}
	if e.primed {
		if e.granule > math.MaxInt64-blockHop {
			return errFrameCount()
		}
		p.PTS, p.Duration = e.granule, blockHop
		p.TrimEnd = e.granule + blockHop - granule
	}
	if err := emit(p); err != nil {
		return err
	}
	for ch := range e.pcm {
		copy(e.pcm[ch][:blockHop], e.pcm[ch][blockHop:])
	}
	e.used, e.primed, e.granule = blockHop, true, granule
	return nil
}
