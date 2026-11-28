package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/pcm"

	wav "github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/internal/audiocodec"
	"github.com/BeatGlow/audio/internal/codecpcm"
)

const (
	// WaveformPoints is the number of stereo points in a complete file waveform.
	WaveformPoints = 2048
	// WaveformChannels is the number of channel values per stereo point.
	WaveformChannels = 2
)

// ErrWaveformFormat indicates that the file has no supported PCM decoder.
var ErrWaveformFormat = errors.New("unsupported waveform audio format")

// WaveForm returns WaveformPoints chronological stereo peaks. Each pair holds
// the left and right peak, in that order, from zero to one. Multichannel audio
// is downmixed to stereo and mono contributes equally to both channels.
// It reads from offset zero without moving or closing stream.
// Supported formats are FLAC, WAVE, PCM AIFF, MP3, AAC-LC in ADTS or MP4,
// ALAC in MP4, and Matroska audio.
func WaveForm(ctx context.Context, stream io.ReaderAt, size int64) ([][2]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	decoder, err := audiocodec.Open(ctx, io.NewSectionReader(stream, 0, size))
	if err != nil {
		switch {
		case errors.Is(err, audiocodec.ErrUnsupportedFormat), errors.Is(err, wav.ErrUnsupported), errors.Is(err, wav.ErrInvalidHeader):
			return nil, fmt.Errorf("%w: %w", ErrWaveformFormat, err)
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
	defer func() { _ = decoder.Close() }()
	cursor := newWaveformCursor(decoder)
	return cursor.measure(ctx, 0, -1)
}

// waveformCursor retains the unused part of a decoder's borrowed block
// until the next range consumes it.
type waveformCursor struct {
	decoder audiocodec.BlockDecoder
	block   codecpcm.Block
	offset  int
	frame   int64
	mix     []StereoSample
	scale   float32
	center  float32
}

func newWaveformCursor(decoder audiocodec.BlockDecoder) waveformCursor {
	format := decoder.PCMFormat()
	cursor := waveformCursor{
		decoder: decoder,
		mix:     waveformMix(format.Layout),
		scale:   float32(math.Ldexp(1, 1-format.Encoding.Bits)),
	}
	if format.Encoding.Kind == pcm.UnsignedPCM {
		cursor.center = float32(math.Ldexp(1, format.Encoding.Bits-1))
	}
	return cursor
}

// measure advances to start and reads count frames. A negative count reads
// through the end of the stream. Ranges must be in forward time order.
func (c *waveformCursor) measure(ctx context.Context, start, count int64) ([][2]float32, error) {
	wave := fileWaveform{framesPerBin: 1}
	skip := start - c.frame
	if skip < 0 {
		return nil, fmt.Errorf("waveform range starts before frame %d", c.frame)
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
			if block.Frames() == 0 {
				return nil, io.ErrNoProgress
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
		if take == 0 {
			continue
		}
		switch {
		case c.block.Int32 != nil:
			addMixedIntegerWaveform(&wave, c.block.Int32, first, c.offset, c.mix, c.scale, c.center)
		case c.block.Float32 != nil:
			addMixedFloatWaveform(&wave, c.block.Float32, first, c.offset, c.mix)
		case c.block.Float64 != nil:
			addMixedFloatWaveform(&wave, c.block.Float64, first, c.offset, c.mix)
		}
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
	peaks        [2 * WaveformPoints]StereoSample
	frames       int64
	framesPerBin int64
}

func (w *fileWaveform) add(peak StereoSample) {
	bin := int(w.frames / w.framesPerBin)
	if bin == len(w.peaks) {
		for i := range WaveformPoints {
			w.peaks[i] = waveformPeak(w.peaks[2*i], w.peaks[2*i+1])
		}
		clear(w.peaks[WaveformPoints:])
		w.framesPerBin *= 2
		bin = WaveformPoints
	}
	w.peaks[bin] = waveformPeak(w.peaks[bin], peak)
	w.frames++
}

func (w *fileWaveform) points() [][2]float32 {
	points := make([][2]float32, WaveformPoints)
	for i := range WaveformPoints {
		first := int64(i) * w.frames / WaveformPoints
		last := max(first, int64(i+1)*w.frames/WaveformPoints-1)
		var peak StereoSample
		for bin := first / w.framesPerBin; bin <= last/w.framesPerBin; bin++ {
			peak = waveformPeak(peak, w.peaks[bin])
		}
		points[i] = [2]float32{peak.Left, peak.Right}
	}
	return points
}

func waveformMagnitude(sample float32) float32 {
	if math.IsNaN(float64(sample)) {
		return 0
	}
	return min(1, max(sample, -sample))
}
