package waveform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// ErrFormat indicates that the file has no supported PCM decoder. It
// matches [media.ErrUnsupported].
var ErrFormat = media.Unsupportedf("waveform: unsupported audio format")

// File returns chronological left/right peak pairs in the range zero to
// one. Zero options produce [DefaultPoints] pairs at the native sample rate.
// Mono contributes equally to both sides. Multichannel PCM is downmixed by
// speaker position and the LFE channel contributes nothing to the mix.
//
// File reads from offset zero without moving or closing stream. It
// returns [ErrFormat] when no registered container and codec
// recognize the input. Import media/container/all and media/codec/all, or the
// packages you need, before calling it.
// If a ReadAt is blocked, the caller must unblock or cancel the transport.
// A nil context returns [audio.ErrNilContext].
//
// Options.PacketLimit bounds the cumulative packets read. If another packet
// would exceed it, File returns [media.ErrPacketLimit] and no peaks.
// Options.MaxDuration bounds the decoded audio. If the stream decodes to
// more frames than that duration holds at the output rate, File stops reading
// and returns [ErrDurationLimit] and no peaks.
func File(ctx context.Context, stream io.ReaderAt, size int64, options Options) ([][Channels]float32, error) {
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
		return nil, ErrFormat
	}
	decoder, err := openDecoder(ctx, io.NewSectionReader(stream, 0, size), options.RateHz, options.PacketLimit)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		switch {
		case errors.Is(err, media.ErrUnsupported):
			return nil, fmt.Errorf("%w: %w", ErrFormat, err)
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
	defer func() { _ = decoder.Close() }()
	cursor := newWaveformCursor(decoder)
	if options.MaxDuration > 0 {
		// The budget is in decoded frames at the output rate, so it means
		// the same for every codec. A budget that overflows int64 is
		// unreachable, so it sets no limit.
		rate := uint64(decoder.PCMFormat().RateHz)
		budget, ok := audio.Rescale(int64(options.MaxDuration), rate, uint64(time.Second), audio.RoundDown)
		if ok && budget < math.MaxInt64 {
			cursor.limit = budget + 1
		}
	}
	peaks, err := cursor.measure(ctx, 0, -1, options.Points)
	if err != nil {
		// A canceled context outranks the error it caused or raced with.
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	return peaks, nil
}

func openDecoder(ctx context.Context, input io.Reader, rateHz, packetLimit int) (media.Reader[float32], error) {
	var options []media.ReaderOption
	if rateHz != DefaultFileRateHz {
		options = append(options, media.WithRateHz(rateHz))
	}
	if packetLimit > 0 {
		options = append(options, media.WithPacketLimit(packetLimit))
	}
	return media.NewReader[float32](ctx, input, options...)
}

// waveformCursor retains the unused part of a borrowed decoder block until
// the next range consumes it.
type waveformCursor struct {
	decoder media.Reader[float32]
	block   audio.Buffer[float32]
	offset  int
	frame   int64
	limit   int64 // Frames at which measure fails; zero is unset.
	mix     []stereoSample
}

func newWaveformCursor(decoder media.Reader[float32]) waveformCursor {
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
		peaks:        make([]stereoSample, 2*points),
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
		if c.limit > 0 && c.frame >= c.limit {
			return nil, ErrDurationLimit
		}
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
	peaks        []stereoSample
	frames       int64
	framesPerBin int64
}

// room returns the frames that still fit in the current bin, coalescing the
// bins first when they are full.
func (w *fileWaveform) room() int {
	bin := int(w.frames / w.framesPerBin)
	if bin == len(w.peaks) {
		half := len(w.peaks) / 2
		for i := range half {
			w.peaks[i] = waveformPeak(w.peaks[2*i], w.peaks[2*i+1])
		}
		clear(w.peaks[half:])
		w.framesPerBin *= 2
		bin = half
	}
	return int(min(int64(bin+1)*w.framesPerBin-w.frames, math.MaxInt32))
}

// addPeak adds n frames with the given peak, all in the current bin.
func (w *fileWaveform) addPeak(peak stereoSample, n int) {
	bin := int(w.frames / w.framesPerBin)
	w.peaks[bin] = waveformPeak(w.peaks[bin], peak)
	w.frames += int64(n)
}

func (w *fileWaveform) points() [][Channels]float32 {
	points := make([][Channels]float32, len(w.peaks)/2)
	first := int64(0)
	for i := range points {
		end, _ := audio.Rescale(w.frames, uint64(i+1), uint64(len(points)), audio.RoundDown)
		last := max(first, end-1)
		var peak stereoSample
		for bin := first / w.framesPerBin; bin <= last/w.framesPerBin; bin++ {
			peak = waveformPeak(peak, w.peaks[bin])
		}
		points[i] = [Channels]float32{peak.left, peak.right}
		first = end
	}
	return points
}

func waveformMagnitude(sample float32) float32 {
	if math.IsNaN(float64(sample)) {
		return 0
	}
	return min(1, max(sample, -sample))
}
