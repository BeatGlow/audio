// Package mp3 decodes MPEG-1, MPEG-2 and MPEG-2.5 Layer III streams.
package mp3

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/internal/codecpcm"
	core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	// HeaderSize is the size of a Layer III frame header.
	HeaderSize = core.HeaderSize

	maxFrameBytes      = 2880
	resyncWindow       = 16 << 10
	resyncBudget       = 128 << 10
	maxFrames          = 1 << 20
	maxSamplesPerFrame = core.MaxSamplesPerChannel
	maxChannels        = 2
	pcmDepth           = 32
)

var (
	// ErrCorruptStream means a complete MP3 frame could not be decoded.
	ErrCorruptStream = errors.New("corrupt MP3 stream")
	// ErrUnsupportedLayer means the stream uses MPEG Audio Layer I or II.
	ErrUnsupportedLayer = errors.New("MPEG audio layer is unsupported")
	// ErrFrameLimit means decoding reached the compressed frame limit.
	ErrFrameLimit = errors.New("MP3 stream exceeds the compressed frame limit")
)

// FrameFormat reports a frame's byte length and sample rate, or zeros when
// the header is invalid or does not specify the bitrate.
func FrameFormat(header []byte) (frameBytes, sampleRate int) {
	return core.FrameFormat(header)
}

// Decoder reads one pass of normalized, signed 32-bit PCM. Use one goroutine
// per decoder. The decoder borrows the source and its caller owns closing it.
type Decoder struct {
	ctx                        context.Context
	input                      *bufio.Reader
	readErr                    error
	core                       core.Decoder
	native                     [maxSamplesPerFrame * maxChannels]float32
	pcm                        [maxChannels][maxSamplesPerFrame]int32
	planes                     [maxChannels][maxSamplesPerFrame]float32
	block                      [maxChannels][]float32
	pending                    bool
	frameCount                 int64
	countKnown                 bool
	channels, sampleRate       int
	frames                     int
	headTrim, remainingSamples int64
	checkedTag                 bool
}

// Open reads the first playable block to determine the channel count. It
// reads from the source's current position and keeps at most one compressed
// search window buffered.
func Open(ctx context.Context, source io.Reader) (*Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source == nil {
		return nil, errors.New("nil MP3 source")
	}
	d := &Decoder{
		ctx:              ctx,
		input:            bufio.NewReaderSize(contextReader{ctx: ctx, source: source}, resyncWindow),
		remainingSamples: -1,
	}
	if err := skipID3(d.input); err != nil {
		return nil, err
	}
	if err := d.nextBlock(); err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("%w: no audio frames", ErrCorruptStream)
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.pending = true
	return d, nil
}

// Format reports the number of channels and the output PCM depth.
func (d *Decoder) Format() (channels, bitsPerSample int) {
	return d.channels, pcmDepth
}

// PCMFormat reports the native floating-point sample rate and layout.
func (d *Decoder) PCMFormat() pcmformat.Format {
	return pcmformat.Format{
		RateHz: d.sampleRate, Layout: codecpcm.Layout(d.channels, 0),
		Encoding: pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32},
	}
}

// FrameCount reports the sample count when the Xing or VBRI header supplies
// one, with known encoder delay and padding removed.
func (d *Decoder) FrameCount() (int64, bool) { return d.frameCount, d.countKnown }

// Close releases the decoder and leaves the input open.
func (d *Decoder) Close() error { return nil }

// BufferedInput reports compressed bytes read ahead of the last decoded frame.
func (d *Decoder) BufferedInput() int { return d.input.Buffered() }

// NextBlock returns a borrowed planar block at native float32 precision.
func (d *Decoder) NextBlock() (codecpcm.Block, error) {
	if err := d.ctx.Err(); err != nil {
		return codecpcm.Block{}, err
	}
	if !d.pending {
		if err := d.nextBlock(); err != nil {
			return codecpcm.Block{}, err
		}
	}
	d.pending = false
	return codecpcm.Block{Float32: d.block[:d.channels:d.channels]}, nil
}

// Decode passes each signed 32-bit block to consume synchronously. The
// channel slices are read-only and valid for the duration of the call.
func (d *Decoder) Decode(consume func([][]int32)) error {
	var planes [maxChannels][]int32
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for ch, src := range block.Float32 {
			dst := d.pcm[ch][:len(src):len(src)]
			for i, value := range src {
				dst[i] = normalizedPCM(value)
			}
			planes[ch] = dst
		}
		consume(planes[:d.channels:d.channels])
	}
}

func (d *Decoder) nextBlock() error {
	d.block = [maxChannels][]float32{}
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		if d.remainingSamples == 0 {
			return io.EOF
		}
		if d.frames == maxFrames {
			return ErrFrameLimit
		}
		frame, err := d.readFrame()
		if err != nil {
			return err
		}
		info := frame.info
		if info.Layer != 3 {
			return ErrUnsupportedLayer
		}
		if !d.checkedTag {
			d.checkedTag = true
			if d.applyMetadata(frame) {
				// A metadata frame does not supply audio or reservoir data.
				d.core.Reset()
				continue
			}
		}
		if d.channels == 0 {
			d.channels, d.sampleRate = info.Channels, info.SampleRateHz
		}
		if info.Channels != d.channels || info.SampleRateHz != d.sampleRate {
			return fmt.Errorf("%w: audio format changed", ErrCorruptStream)
		}
		d.frames++
		if d.convertBlock(frame.samples) {
			return nil
		}
	}
}

// decodedFrame borrows compressed bytes from the reader's buffer until the
// next peek. A metadata parser can inspect them without building a packet copy.
type decodedFrame struct {
	info    core.FrameInfo
	bytes   []byte
	samples int
}

func (d *Decoder) readFrame() (decodedFrame, error) {
	window := maxFrameBytes
	if d.channels == 0 {
		window = resyncWindow
	}
	var discarded, tags, tagBytes int
	expectedOffset := d.frames != 0
	for {
		if err := d.ctx.Err(); err != nil {
			return decodedFrame{}, err
		}
		data, err := d.peek(window)
		if expectedOffset && len(data) != 0 && data[0] != 0xff {
			if size := trailerPrefixSize(data); size != 0 {
				if data[0] == 0 {
					discarded += size
				} else {
					tags++
					tagBytes += size
				}
				if discarded > resyncBudget || tags > maxLeadingTags || tagBytes > maxLeadingTagBytes {
					if err != nil && !errors.Is(err, io.EOF) {
						return decodedFrame{}, err
					}
					return decodedFrame{}, io.EOF
				}
				// A complete frame can follow these bytes. Skip recognized
				// metadata without resetting the bit reservoir or scanning
				// tag payload for MPEG sync words.
				if err != nil {
					size = min(size, d.input.Buffered())
				}
				if _, err := d.input.Discard(size); err != nil {
					return decodedFrame{}, err
				}
				continue
			}
		}
		if err != nil {
			// A source can stop after a complete frame and a partial trailer.
			if length := d.core.NextFrameSize(data); length != 0 {
				data = data[:length]
			}
		}
		var info core.FrameInfo
		samples := d.core.DecodeFrame(data, d.native[:], &info, isTrailer)
		if info.Layer != 0 {
			frame := decodedFrame{info: info, bytes: data[info.FrameOffset:info.FrameBytes], samples: samples}
			// Peek already buffered all these bytes, so Discard cannot fail.
			_, _ = d.input.Discard(info.FrameBytes)
			return frame, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if length, _ := FrameFormat(data); length > len(data) {
					return decodedFrame{}, fmt.Errorf("%w: truncated final frame", ErrCorruptStream)
				}
				return decodedFrame{}, io.EOF
			}
			return decodedFrame{}, err
		}
		if window != resyncWindow {
			window = resyncWindow
			continue
		}
		// Keep one possible frame plus its following header in case its
		// audio bytes or the header needed for sync cross this window.
		drop := len(data) - maxFrameBytes - HeaderSize
		discarded += drop
		if discarded > resyncBudget {
			return decodedFrame{}, fmt.Errorf("%w: frame sync not found", ErrCorruptStream)
		}
		_, _ = d.input.Discard(drop)
		expectedOffset = false
	}
}

// peek retains a terminal read error until the complete frames already in
// the buffer have been delivered. Peek itself clears the buffered error.
func (d *Decoder) peek(window int) ([]byte, error) {
	if d.readErr != nil {
		data, _ := d.input.Peek(min(window, d.input.Buffered()))
		return data, d.readErr
	}
	data, err := d.input.Peek(window)
	d.readErr = err
	return data, err
}

func (d *Decoder) convertBlock(samples int) bool {
	if samples == 0 {
		// A confirmed frame may be missing reservoir history after a cut.
		// Keep its position in the sample timeline as silence.
		samples = maxSamplesPerFrame
		if d.sampleRate < 32_000 {
			samples /= 2
		}
		clear(d.native[:samples*d.channels])
	}
	first := min(d.headTrim, int64(samples))
	d.headTrim -= first
	count := int64(samples) - first
	if d.remainingSamples >= 0 {
		count = min(count, d.remainingSamples)
		d.remainingSamples -= count
	}
	if count == 0 {
		return false
	}
	input := d.native[first*int64(d.channels) : (first+count)*int64(d.channels)]
	left := d.planes[0][:count:count]
	d.block[0] = left
	if d.channels == 1 {
		copy(left, input)
		return true
	}
	right := d.planes[1][:count:count]
	d.block[1] = right
	input = input[:2*len(left)]
	for i := range left {
		left[i] = input[2*i]
		right[i] = input[2*i+1]
	}
	return true
}

func normalizedPCM(value float32) int32 {
	switch {
	case value >= 1:
		return math.MaxInt32
	case value <= -1:
		return math.MinInt32
	case math.IsNaN(float64(value)):
		return 0
	default:
		return int32(value * (1 << (pcmDepth - 1)))
	}
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p)
}
