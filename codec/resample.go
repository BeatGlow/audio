package codec

import (
	"context"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/pcm"
)

const resampleBlockSize = 1024

func resampleDecoder(ctx context.Context, decoder Decoder, rate int) (Decoder, error) {
	format := decoder.PCMFormat()
	inputRate := format.RateHz
	reader, err := newResampleReader(decoder, rate)
	if err != nil {
		return nil, err
	}
	format.RateHz = rate
	d := &resampledDecoder{
		ctx: ctx, native: decoder, read: reader.read, format: format, inputRate: inputRate, metadata: decoder.Metadata(),
	}
	nativeCounter, counted := decoder.(FrameCounter)
	seekable := reader.seeker != nil
	counter := resampledFrameCounter{nativeCounter, inputRate, rate}
	seeker := resampledFrameSeeker{d, reader.seeker, nativeCounter}
	switch {
	case counted && seekable:
		return struct {
			Decoder
			FrameCounter
			FrameSeeker
		}{d, counter, seeker}, nil
	case counted:
		return struct {
			Decoder
			FrameCounter
		}{d, counter}, nil
	case seekable:
		return struct {
			Decoder
			FrameSeeker
		}{d, seeker}, nil
	default:
		return d, nil
	}
}

type resampleBlockReader struct {
	read   func() (Block, error)
	seeker FrameSeeker
}

func newResampleReader(decoder Decoder, rate int) (resampleBlockReader, error) {
	format := decoder.PCMFormat()
	switch {
	case format.Encoding.Kind == audio.SignedPCM:
		return resampleReader(decoder, rate, func(planes [][]int32) Block {
			return Block{Int32: planes}
		})
	case format.Encoding.Kind == audio.UnsignedPCM:
		codes := make(audio.Buffer[int32], len(format.Layout))
		planes := make([][]int32, len(codes))
		for ch := range codes {
			codes[ch] = make([]int32, resampleBlockSize)
		}
		return resampleReader(decoder, rate, func(source [][]uint32) Block {
			for ch, channel := range source {
				planes[ch] = codes[ch][:len(channel):len(channel)]
				for frame, code := range channel {
					planes[ch][frame] = int32(code)
				}
			}
			return Block{Int32: planes}
		})
	case format.Encoding.Bits == 32:
		return resampleReader(decoder, rate, func(planes [][]float32) Block {
			return Block{Float32: planes}
		})
	default:
		return resampleReader(decoder, rate, func(planes [][]float64) Block {
			return Block{Float64: planes}
		})
	}
}

func resampleReader[T audio.Sample](decoder Decoder, rate int, pack func([][]T) Block) (resampleBlockReader, error) {
	native := decoder.PCMFormat()
	source, err := pcm.SourceFromDecoder[T](decoder, native.Encoding)
	if err != nil {
		return resampleBlockReader{}, err
	}
	source, err = pcm.ResampleSource(source, rate)
	if err != nil {
		return resampleBlockReader{}, err
	}
	buffer := make(audio.Buffer[T], len(native.Layout))
	planes := make([][]T, len(buffer))
	for ch := range buffer {
		buffer[ch] = make([]T, resampleBlockSize)
	}
	seeker, _ := source.(FrameSeeker)
	return resampleBlockReader{seeker: seeker, read: func() (Block, error) {
		n, err := source.ReadFrames(buffer)
		if n == 0 {
			return Block{}, err
		}
		for ch := range buffer {
			planes[ch] = buffer[ch][:n:n]
		}
		return pack(planes), err
	}}, nil
}

type resampledDecoder struct {
	ctx       context.Context
	native    Decoder
	read      func() (Block, error)
	format    pcm.Format
	inputRate int
	frames    int64
	terminal  error
	metadata  Metadata
	pending   []MetadataUpdate
	updates   []MetadataUpdate
}

func (d *resampledDecoder) PCMFormat() pcm.Format { return d.format.Clone() }
func (d *resampledDecoder) Metadata() Metadata    { return d.metadata }

func (d *resampledDecoder) TakeMetadataUpdates() []MetadataUpdate {
	updates := d.updates
	d.updates = nil
	return updates
}

func (d *resampledDecoder) NextBlock() (Block, error) {
	if d.read == nil {
		return Block{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return Block{}, d.terminal
	}
	if err := d.ctx.Err(); err != nil {
		return Block{}, err
	}
	block, err := d.read()
	d.frames += int64(block.Frames())
	for _, update := range d.native.TakeMetadataUpdates() {
		if frame, ok := resampledFrame(update.Frame, d.inputRate, d.format.RateHz); ok {
			update.Frame = frame
			d.pending = append(d.pending, update)
		}
	}
	count := 0
	for _, update := range d.pending {
		if update.Frame > d.frames {
			break
		}
		count++
		d.metadata = update.Metadata
		if len(d.updates) == 64 {
			d.updates = d.updates[:0]
		}
		d.updates = append(d.updates, update)
	}
	d.pending = slices.Delete(d.pending, 0, count)
	if block.Frames() == 0 && err == nil {
		err = io.ErrNoProgress
	}
	d.terminal = err
	if block.Frames() != 0 {
		return block, nil
	}
	return Block{}, err
}

type resampledFrameSeeker struct {
	decoder *resampledDecoder
	filter  FrameSeeker
	counter FrameCounter
}

func (s resampledFrameSeeker) SeekFrame(frame int64) error {
	d := s.decoder
	if frame < 0 {
		return fmt.Errorf("invalid resampled seek frame %d", frame)
	}
	if d.read == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	var terminal error
	if s.counter != nil {
		counter := resampledFrameCounter{s.counter, d.inputRate, d.format.RateHz}
		if count, known := counter.FrameCount(); known {
			if frame > count {
				return fmt.Errorf("invalid resampled seek frame %d beyond %d", frame, count)
			}
			if frame == count {
				terminal = io.EOF
			}
		}
	}
	if terminal == nil {
		if err := s.filter.SeekFrame(frame); err != nil {
			return err
		}
	}
	d.frames, d.terminal, d.pending = frame, terminal, nil
	d.metadata = d.native.Metadata()
	_ = d.native.TakeMetadataUpdates()
	d.updates = []MetadataUpdate{{Frame: frame, Exact: true, Metadata: d.metadata}}
	return nil
}

func (d *resampledDecoder) Close() error {
	if d.read == nil {
		return nil
	}
	d.read = nil
	return d.native.Close()
}

type resampledFrameCounter struct {
	native                FrameCounter
	inputRate, outputRate int
}

func (c resampledFrameCounter) FrameCount() (int64, bool) {
	frames, known := c.native.FrameCount()
	if !known {
		return 0, false
	}
	return resampledFrame(frames, c.inputRate, c.outputRate)
}

// Ceiling keeps a metadata update from being delivered before its native
// presentation time. The resampler uses the same rounding for its length.
func resampledFrame(frame int64, inputRate, outputRate int) (int64, bool) {
	if frame < 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(uint64(frame), uint64(outputRate))
	if hi >= uint64(inputRate) {
		return 0, false
	}
	scaled, remainder := bits.Div64(hi, lo, uint64(inputRate))
	if scaled > math.MaxInt64 || scaled == math.MaxInt64 && remainder != 0 {
		return 0, false
	}
	if remainder != 0 {
		scaled++
	}
	return int64(scaled), true
}
