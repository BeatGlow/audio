package matroska

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
)

// PCM encodes one Matroska track using unsigned 8-bit, signed 16-, 24-, or
// 32-bit, or IEEE float32 or float64 PCM. It uses the conventional unmasked
// WAVE speaker order for up to eight channels and accepts reordered planes.
type PCM struct {
	// BigEndian selects the big-endian mapping for integer PCM.
	BigEndian bool
}

var _ audio.EncoderSpec = PCM{}

// OpenEncoder implements audio.EncoderSpec.
func (p PCM) OpenEncoder(ctx context.Context, w io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	format := cfg.PCMFormat()
	channels := len(format.Layout)
	if channels < 1 || channels > 8 {
		return nil, fmt.Errorf("%w: Matroska PCM requires 1 to 8 channels", audio.ErrFormat)
	}
	order := make([]int, channels)
	for i, speaker := range audio.LayoutFromMask(channels, 0) {
		input := slices.Index(format.Layout, speaker)
		if input < 0 && channels == 1 && format.Layout[0] == audio.FrontCenter {
			input = 0
		}
		if input < 0 {
			return nil, fmt.Errorf("%w: unsupported Matroska PCM layout %v", audio.ErrFormat, format.Layout)
		}
		order[i] = input
	}
	id := "A_PCM/INT/LIT"
	if p.BigEndian {
		id = "A_PCM/INT/BIG"
	}
	bits := format.Encoding.Bits
	switch format.Encoding.Kind {
	case audio.SignedPCM:
		if bits != 16 && bits != 24 && bits != 32 {
			return nil, fmt.Errorf("%w: Matroska requires 16-, 24-, or 32-bit signed PCM", audio.ErrFormat)
		}
	case audio.UnsignedPCM:
		if bits != 8 {
			return nil, fmt.Errorf("%w: Matroska requires 8-bit unsigned PCM", audio.ErrFormat)
		}
	case audio.FloatPCM:
		if p.BigEndian || bits != 32 && bits != 64 {
			return nil, fmt.Errorf("%w: Matroska requires little-endian 32- or 64-bit float PCM", audio.ErrFormat)
		}
		id = "A_PCM/FLOAT/IEEE"
	default:
		return nil, audio.ErrFormat
	}
	if count, known := cfg.FrameCount(); known {
		if _, ok := audio.TimeAtFrame(count, format.RateHz); !ok {
			return nil, audio.ErrEncodeFrameCount
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := matroskastream.NewWriter(w, matroskastream.Track{
		CodecID: id, SampleRate: format.RateHz, Channels: channels, BitDepth: bits,
	}, matroskastream.WriteOptions{Metadata: cfg.Metadata(), StrictMetadata: cfg.StrictMetadata()})
	if err != nil {
		return nil, err
	}
	pcm := pcmOutput{out: out, order: order, width: bits / 8, rate: format.RateHz}
	switch format.Encoding.Kind {
	case audio.SignedPCM:
		enc := &pcmEncoder[int32]{pcmOutput: pcm, pack: packMatroskaInteger[int32](bits/8, p.BigEndian)}
		if channels == 2 && !p.BigEndian {
			switch bits {
			case 16:
				enc.packStereo = packStereo16PCM
			case 24:
				enc.packStereo = packStereo24PCM
			}
		}
		return enc, nil
	case audio.UnsignedPCM:
		return &pcmEncoder[uint32]{pcmOutput: pcm, pack: packMatroskaInteger[uint32](1, p.BigEndian)}, nil
	default:
		if bits == 32 {
			return &pcmEncoder[float32]{pcmOutput: pcm, pack: packMatroskaFloat32}, nil
		}
		return &pcmEncoder[float64]{pcmOutput: pcm, pack: packMatroskaFloat64}, nil
	}
}

type pcmOutput struct {
	out         *matroskastream.Writer
	order       []int
	data        []byte
	frames      int64
	width, rate int
}

type pcmEncoder[T audio.Sample] struct {
	pcmOutput
	pack       func([]byte, []T, int)
	packStereo func([]byte, []T, []T)
}

func (e *pcmEncoder[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	frames := src.Frames()
	if int64(frames) > math.MaxInt64-e.frames {
		return 0, audio.ErrEncodeFrameCount
	}
	start, _ := audio.TimeAtFrame(e.frames, e.rate)
	end, ok := audio.TimeAtFrame(e.frames+int64(frames), e.rate)
	if !ok {
		return 0, audio.ErrEncodeFrameCount
	}
	size := frames * len(e.order) * e.width
	e.data = slices.Grow(e.data[:0], size)[:size]
	// Choose a sample packer at open, and write whole planes with a
	// constant word width instead of calling back for every sample.
	if e.packStereo != nil {
		e.packStereo(e.data, src[e.order[0]][:frames], src[e.order[1]][:frames])
	} else {
		stride := len(e.order) * e.width
		for ch, source := range e.order {
			e.pack(e.data[ch*e.width:], src[source][:frames], stride)
		}
	}
	if err := e.out.WritePacket(matroskastream.AudioPacket{
		Data: e.data, Timestamp: start, Duration: end - start,
	}); err != nil {
		return 0, err
	}
	e.frames += int64(frames)
	return frames, nil
}

func (e *pcmEncoder[T]) Finish() error { return e.out.Finish() }

func (e *pcmEncoder[T]) Release() error {
	*e = pcmEncoder[T]{}
	return nil
}

// packMatroskaInteger selects a plane packer so width and byte order stay
// out of the per-sample loop.
func packMatroskaInteger[T int32 | uint32](width int, bigEndian bool) func([]byte, []T, int) {
	switch {
	case width == 1:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				dst[i*stride] = byte(sample)
			}
		}
	case width == 2 && bigEndian:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				binary.BigEndian.PutUint16(dst[i*stride:], uint16(sample))
			}
		}
	case width == 2:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				binary.LittleEndian.PutUint16(dst[i*stride:], uint16(sample))
			}
		}
	case width == 3 && bigEndian:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				word := dst[i*stride:][:3]
				binary.BigEndian.PutUint16(word, uint16(sample>>8))
				word[2] = byte(sample)
			}
		}
	case width == 3:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				word := dst[i*stride:][:3]
				binary.LittleEndian.PutUint16(word, uint16(sample))
				word[2] = byte(sample >> 16)
			}
		}
	case bigEndian:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				binary.BigEndian.PutUint32(dst[i*stride:], uint32(sample))
			}
		}
	default:
		return func(dst []byte, src []T, stride int) {
			for i, sample := range src {
				binary.LittleEndian.PutUint32(dst[i*stride:], uint32(sample))
			}
		}
	}
}

func packMatroskaFloat32(dst []byte, src []float32, stride int) {
	for i, sample := range src {
		binary.LittleEndian.PutUint32(dst[i*stride:], math.Float32bits(sample))
	}
}

func packMatroskaFloat64(dst []byte, src []float64, stride int) {
	for i, sample := range src {
		binary.LittleEndian.PutUint64(dst[i*stride:], math.Float64bits(sample))
	}
}

func packStereo16PCM(dst []byte, left, right []int32) {
	right = right[:len(left)]
	for i, l := range left {
		pair := uint32(uint16(l)) | uint32(right[i])<<16
		binary.LittleEndian.PutUint32(dst, pair)
		dst = dst[4:]
	}
}

func packStereo24PCM(dst []byte, left, right []int32) {
	right = right[:len(left)]
	for i, l := range left {
		r := uint32(right[i])
		pair := uint32(l)&0xffffff | r<<24
		_ = dst[5]
		binary.LittleEndian.PutUint32(dst, pair)
		binary.LittleEndian.PutUint16(dst[4:], uint16(r>>8))
		dst = dst[6:]
	}
}
