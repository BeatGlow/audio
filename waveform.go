package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/codec/alac"
	wav "github.com/BeatGlow/audio/codec/wave"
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
	stream = waveformContextReader{ctx: ctx, ReaderAt: stream}
	header, err := detectAudioFile(stream, size)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	wave := fileWaveform{framesPerBin: 1}
	input := io.NewSectionReader(stream, 0, size)
	switch header.kind {
	case audioFileFLAC, audioFileWAV, audioFileMP3:
		err = measureCodec(ctx, input, &wave)
	case audioFileAIFF, audioFileAIFC:
		err = measureAIFF(ctx, stream, size, header.kind == audioFileAIFC, &wave)
	case audioFileADTS:
		err = measureADTS(ctx, io.NewSectionReader(stream, header.offset, size-header.offset), &wave)
	case audioFileMP4:
		if header.format.Codec == CodecAAC {
			err = measureMP4AAC(ctx, input, &wave)
		} else {
			// The ALAC decoder can locate a track beyond the source format
			// probe's metadata budget.
			err = measureCodec(ctx, input, &wave)
			if header.format.Codec == "" && errors.Is(err, codec.ErrUnsupportedFormat) {
				err = measureMP4AAC(ctx, input, &wave)
			}
		}
	case audioFileMatroska:
		err = measureMatroska(ctx, input, &wave)
	default:
		return nil, ErrWaveformFormat
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if wave.frames == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return wave.points(), nil
}

func measureCodec(ctx context.Context, input io.Reader, wave *fileWaveform) (err error) {
	// Keep a decoder panic from terminating the waveform worker.
	defer func() {
		if recover() != nil {
			err = errors.New("invalid audio codec data")
		}
	}()
	decoder, err := codec.Open(ctx, input)
	if err != nil {
		switch {
		case errors.Is(err, codec.ErrUnsupportedFormat), errors.Is(err, wav.ErrUnsupported), errors.Is(err, wav.ErrInvalidHeader):
			return fmt.Errorf("%w: %w", ErrWaveformFormat, err)
		case errors.Is(err, io.EOF):
			return io.ErrUnexpectedEOF
		default:
			return err
		}
	}
	channels, _ := decoder.Format()
	var mix []StereoSample
	switch decoder := decoder.(type) {
	case *wav.Decoder:
		mask := decoder.ChannelMask()
		if decoder.FloatPCM() {
			mix := waveformMix(channels, mask, false)
			return decoder.DecodeFloat(func(block [][]float32) {
				addMixedFloatWaveform(wave, block, mix)
			})
		}
		if mask != 0 && channels != 1 && (channels != 2 || mask != waveFL|waveFR) {
			mix = waveformMix(channels, mask, false)
		}
	case *alac.Decoder:
		switch channels {
		case 4:
			// ALAC orders these planes as left, right, center, rear center.
			mix = waveformMix(channels, waveFL|waveFR|waveFC|waveBC, false)
		case 7:
			// ALAC puts the rear center after the left and right surrounds.
			mix = waveformMix(channels, 0, false)
			mix[4], mix[5], mix[6] = mix[5], mix[6], mix[4]
		}
	}
	return measureDecodedWaveform(decoder, mix, wave)
}

type waveformContextReader struct {
	ctx context.Context
	io.ReaderAt
}

func (r waveformContextReader) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.ReaderAt.ReadAt(p, offset)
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
