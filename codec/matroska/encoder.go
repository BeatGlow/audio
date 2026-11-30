package matroska

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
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
	out, err := codec.NewMatroskaWriter(w, codec.MatroskaTrack{
		CodecID: id, SampleRate: format.RateHz, Channels: channels, BitDepth: bits,
	}, codec.MatroskaWriteOptions{Metadata: cfg.Metadata(), StrictMetadata: cfg.StrictMetadata()})
	if err != nil {
		return nil, err
	}
	pcm := pcmOutput{out: out, order: order, width: bits / 8, rate: format.RateHz, bigEndian: p.BigEndian}
	switch format.Encoding.Kind {
	case audio.SignedPCM:
		return &pcmEncoder[int32]{pcmOutput: pcm, word: func(v int32) uint64 { return uint64(uint32(v)) }}, nil
	case audio.UnsignedPCM:
		return &pcmEncoder[uint32]{pcmOutput: pcm, word: func(v uint32) uint64 { return uint64(v) }}, nil
	default:
		if bits == 32 {
			return &pcmEncoder[float32]{pcmOutput: pcm, word: func(v float32) uint64 { return uint64(math.Float32bits(v)) }}, nil
		}
		return &pcmEncoder[float64]{pcmOutput: pcm, word: math.Float64bits}, nil
	}
}

type pcmOutput struct {
	out         *codec.MatroskaWriter
	order       []int
	data        []byte
	frames      int64
	width, rate int
	bigEndian   bool
}

type pcmEncoder[T audio.Sample] struct {
	pcmOutput
	word func(T) uint64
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
	startByte, step := 0, 1
	if e.bigEndian {
		startByte, step = e.width-1, -1
	}
	offset := 0
	for i := range frames {
		for _, ch := range e.order {
			word := e.word(src[ch][i])
			for j := range e.width {
				e.data[offset+startByte+j*step] = byte(word >> (j * 8))
			}
			offset += e.width
		}
	}
	if err := e.out.WritePacket(codec.MatroskaAudioPacket{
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
