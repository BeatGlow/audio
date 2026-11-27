package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/codec"
	wav "github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/internal/pcmformat"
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
	decoder, err := codec.OpenBlocks(ctx, io.NewSectionReader(stream, 0, size))
	if err != nil {
		switch {
		case errors.Is(err, codec.ErrUnsupportedFormat), errors.Is(err, wav.ErrUnsupported), errors.Is(err, wav.ErrInvalidHeader):
			return nil, fmt.Errorf("%w: %w", ErrWaveformFormat, err)
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
	defer func() { _ = decoder.Close() }()
	return measureWaveform(ctx, decoder, 0, -1)
}

// measureWaveform skips the first frames and stops after count frames.
// A negative count reads through the end of the stream.
func measureWaveform(ctx context.Context, decoder codec.BlockDecoder, skip, count int64) ([][2]float32, error) {
	wave := fileWaveform{framesPerBin: 1}
	format := decoder.PCMFormat()
	mix := waveformMix(format.Layout)
	scale := float32(math.Ldexp(1, 1-format.Encoding.Bits))
	var center float32
	if format.Encoding.Kind == pcmformat.UnsignedPCM {
		center = float32(math.Ldexp(1, format.Encoding.Bits-1))
	}
	for count != 0 {
		block, err := decoder.NextBlock()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		frames := int64(block.Frames())
		if frames == 0 {
			return nil, io.ErrNoProgress
		}
		first := min(skip, frames)
		skip -= first
		take := frames - first
		if count >= 0 {
			take = min(take, count)
			count -= take
		}
		if take == 0 {
			continue
		}
		start, end := int(first), int(first+take)
		switch {
		case block.Int32 != nil:
			addMixedIntegerWaveform(&wave, block.Int32, start, end, mix, scale, center)
		case block.Float32 != nil:
			addMixedFloatWaveform(&wave, block.Float32, start, end, mix)
		case block.Float64 != nil:
			addMixedFloatWaveform(&wave, block.Float64, start, end, mix)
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
