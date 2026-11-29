package waveform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
)

// ErrWaveformFormat indicates that the file has no supported PCM decoder.
var ErrWaveformFormat = errors.New("waveform: unsupported audio format")

// WaveForm returns chronological left/right peak pairs in the range zero to
// one. Zero options produce [DefaultPoints] pairs at the native sample rate.
// Mono contributes equally to both sides. Multichannel PCM is downmixed by
// speaker position and the LFE channel contributes nothing to the mix.
//
// WaveForm reads from offset zero without moving or closing stream. It
// returns [ErrWaveformFormat] when no registered decoder recognizes the input.
// If a ReadAt is blocked, the caller must unblock or cancel the transport.
// A nil context returns [audio.ErrNilContext].
func WaveForm(ctx context.Context, stream io.ReaderAt, size int64, options Options) ([][Channels]float32, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	options, err := options.fileOptions()
	if err != nil {
		return nil, err
	}
	if stream == nil || size < 0 {
		return nil, ErrWaveformFormat
	}
	decoder, err := openDecoder(ctx, io.NewSectionReader(stream, 0, size), options.SampleRate)
	if err != nil {
		switch {
		case errors.Is(err, audio.ErrUnsupportedFormat):
			return nil, fmt.Errorf("%w: %w", ErrWaveformFormat, err)
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
	defer func() { _ = decoder.Close() }()
	cursor := newWaveformCursor(decoder)
	return cursor.measure(ctx, 0, -1, options.Points)
}

func openDecoder(ctx context.Context, input io.Reader, sampleRate int) (audio.Decoder[float32], error) {
	var options []audio.DecodeOption
	if sampleRate != DefaultFileSampleRate {
		options = append(options, audio.WithSampleRate(sampleRate))
	}
	return audio.NewDecoder[float32](ctx, input, options...)
}

// waveformCursor retains the unused part of a borrowed decoder block until
// the next range consumes it.
type waveformCursor struct {
	decoder audio.Decoder[float32]
	block   audio.Buffer[float32]
	offset  int
	frame   int64
	mix     []audio.StereoSample
}

func newWaveformCursor(decoder audio.Decoder[float32]) waveformCursor {
	return waveformCursor{
		decoder: decoder,
		mix:     waveformMix(decoder.PCMFormat().Layout),
	}
}

// measure advances to start and reads count frames. A negative count reads
// through the end of the stream. Ranges must be in forward time order.
func (c *waveformCursor) measure(ctx context.Context, start, count int64, points int) ([][Channels]float32, error) {
	skip := start - c.frame
	if skip < 0 {
		return nil, fmt.Errorf("waveform: range starts before frame %d", c.frame)
	}
	wave := fileWaveform{
		peaks:        make([]audio.StereoSample, 2*points),
		framesPerBin: 1,
	}
	for count != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c.offset == c.block.Frames() {
			block, err := c.decoder.NextBlock()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			c.block, c.offset = block, 0
		}
		available := int64(c.block.Frames() - c.offset)
		discard := min(skip, available)
		skip -= discard
		take := available - discard
		if count >= 0 {
			take = min(take, count)
			count -= take
		}
		first := c.offset + int(discard)
		c.offset = first + int(take)
		c.frame += discard + take
		addMixedWaveform(&wave, c.block, first, c.offset, c.mix)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if wave.frames == 0 || skip != 0 || count > 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return wave.points(), nil
}

// Coalesce adjacent bins when the buffer fills. This keeps memory bounded
// when a decoder cannot provide an exact frame count before reading the file.
type fileWaveform struct {
	peaks        []audio.StereoSample
	frames       int64
	framesPerBin int64
}

func (w *fileWaveform) add(peak audio.StereoSample) {
	bin := int(w.frames / w.framesPerBin)
	if bin == len(w.peaks) {
		bin = len(w.peaks) / 2
		for i := range bin {
			w.peaks[i] = waveformPeak(w.peaks[2*i], w.peaks[2*i+1])
		}
		clear(w.peaks[bin:])
		w.framesPerBin *= 2
	}
	w.peaks[bin] = waveformPeak(w.peaks[bin], peak)
	w.frames++
}

func (w *fileWaveform) points() [][Channels]float32 {
	points := make([][Channels]float32, len(w.peaks)/2)
	first := int64(0)
	for i := range points {
		hi, lo := bits.Mul64(uint64(i+1), uint64(w.frames))
		end, _ := bits.Div64(hi, lo, uint64(len(points)))
		last := max(first, int64(end)-1)
		var peak audio.StereoSample
		for bin := first / w.framesPerBin; bin <= last/w.framesPerBin; bin++ {
			peak = waveformPeak(peak, w.peaks[bin])
		}
		points[i] = [Channels]float32{peak.Left, peak.Right}
		first = int64(end)
	}
	return points
}

func waveformMagnitude(sample float32) float32 {
	if math.IsNaN(float64(sample)) {
		return 0
	}
	return min(1, max(sample, -sample))
}
