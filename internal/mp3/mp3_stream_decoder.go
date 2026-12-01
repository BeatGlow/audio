// Package mp3 decodes MPEG-1, MPEG-2 and MPEG-2.5 Layer III streams.
package mp3

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp3/header"
)

const (
	maxFrameBytes      = 2880
	resyncWindow       = 16 << 10
	resyncBudget       = 128 << 10
	maxFrames          = 1 << 20
	maxSamplesPerFrame = 1152
	maxChannels        = 2
	pcmDepth           = 32
)

var (
	// ErrCorruptStream means a complete MP3 frame could not be decoded.
	ErrCorruptStream = header.ErrCorruptStream

	// ErrFrameLimit means decoding reached the compressed frame limit.
	ErrFrameLimit = errors.New("MP3 stream exceeds the compressed frame limit")
)

// StreamDecoder reads one pass of normalized, signed 32-bit PCM. Use one goroutine
// per decoder. The decoder borrows the source and its caller owns closing it.
type StreamDecoder struct {
	ctx                        context.Context
	input                      *bufio.Reader
	readErr                    error
	terminalErr                error
	core                       LayerIIIPCMDecoder
	freeFormatBytes            int
	native                     [maxSamplesPerFrame * maxChannels]float32
	pcm                        [maxChannels][maxSamplesPerFrame]int32
	planes                     [maxChannels][maxSamplesPerFrame]float32
	block                      [maxChannels][]float32
	pending                    bool
	frameCount                 int64
	countKnown                 bool
	countGapless               bool
	channels, sampleRate       int
	frames                     int
	headTrim, remainingSamples int64
	checkedTag                 bool
}

// Open reads the first playable block to determine the channel count. It
// reads from the source's current position and keeps at most one compressed
// search window buffered.
func Open(ctx context.Context, source io.Reader) (*StreamDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source == nil {
		return nil, errors.New("nil MP3 source")
	}
	d := &StreamDecoder{
		ctx: ctx,
		input: bufio.NewReaderSize(contextReader{
			ctx:    ctx,
			source: source,
		}, resyncWindow),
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
func (d *StreamDecoder) Format() (channels, bitsPerSample int) {
	return d.channels, pcmDepth
}

// PCMFormat reports the native floating-point sample rate and layout.
func (d *StreamDecoder) PCMFormat() audio.Format {
	return audio.Format{
		RateHz: d.sampleRate,
		Layout: audio.LayoutFromMask(d.channels, 0),
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
}

// FrameCount reports the sample count when the Xing or VBRI header supplies
// one, with known encoder delay and padding removed.
func (d *StreamDecoder) FrameCount() (int64, bool) { return d.frameCount, d.countKnown }

// Close releases the decoder and leaves the input open.
func (d *StreamDecoder) Close() error { return nil }

// BufferedInput reports compressed bytes read ahead of the last decoded frame.
func (d *StreamDecoder) BufferedInput() int { return d.input.Buffered() }

// NextBlock returns a borrowed planar block at native float32 precision.
func (d *StreamDecoder) NextBlock() (audio.Buffer[float32], error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.terminalErr != nil {
		return nil, d.terminalErr
	}
	if !d.pending {
		if err := d.nextBlock(); err != nil {
			d.terminalErr = err
			return nil, err
		}
	}
	d.pending = false
	return audio.Buffer[float32](d.block[:d.channels:d.channels]), nil
}

// Decode passes each signed 32-bit block to consume synchronously. The
// channel slices are read-only and valid for the duration of the call.
func (d *StreamDecoder) Decode(consume func([][]int32)) error {
	var planes [maxChannels][]int32
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for ch, src := range block {
			dst := d.pcm[ch][:len(src):len(src)]
			for i, value := range src {
				dst[i] = normalizedPCM(value)
			}
			planes[ch] = dst
		}
		consume(planes[:d.channels:d.channels])
	}
}

func (d *StreamDecoder) nextBlock() error {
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
			if errors.Is(err, io.EOF) && d.countGapless && d.remainingSamples > 0 {
				return fmt.Errorf("%w: stream ended %d samples before its gapless count", ErrCorruptStream, d.remainingSamples)
			}
			return err
		}
		if !d.checkedTag {
			d.checkedTag = true
			header, _, err := header.Parse(frame, d.freeFormatBytes)
			if err != nil {
				return err
			}
			if d.applyMetadata(frame, header.SampleRate, header.Channels) {
				continue
			}
		}
		info, err := d.core.DecodeFrameSized(frame, d.native[:], d.freeFormatBytes)
		if err != nil {
			return fmt.Errorf("%w: frame %d: %w", ErrCorruptStream, d.frames+1, err)
		}
		if d.channels == 0 {
			d.channels, d.sampleRate = info.Channels, info.SampleRate
		}
		d.frames++
		if d.convertBlock(info.Samples) {
			return nil
		}
	}
}

// readFrame borrows a complete frame until the next read. Once synchronized,
// only known metadata or padding may interrupt the frame sequence.
func (d *StreamDecoder) readFrame() ([]byte, error) {
	var discarded, tags, tagBytes int
	for {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		prefix, err := d.peek(header.HeaderSize)
		if len(prefix) == 0 {
			return nil, err
		}
		if header.IsLayerIIIHeader(prefix) {
			return d.readAudioFrame(prefix)
		}
		if !d.checkedTag || prefix[0] == 0xff {
			return nil, frameReadError(err)
		}
		data, err := d.peek(maxFrameBytes)
		size := trailerPrefixSize(data)
		if size == 0 {
			return nil, frameReadError(err)
		}
		if data[0] == 0 {
			discarded += size
		} else {
			tags++
			tagBytes += size
		}
		if discarded > resyncBudget || tags > maxLeadingTags || tagBytes > maxLeadingTagBytes {
			return nil, frameReadError(err)
		}
		if err != nil {
			size = min(size, len(data))
		}
		if _, err := d.input.Discard(size); err != nil {
			return nil, err
		}
	}
}

func (d *StreamDecoder) readAudioFrame(framePrefix []byte) ([]byte, error) {
	free := header.IsFreeFormat(framePrefix)
	if d.checkedTag && free != (d.freeFormatBytes != 0) {
		return nil, fmt.Errorf("%w: free-format framing changed", ErrCorruptStream)
	}
	if free && d.freeFormatBytes == 0 {
		prefix, err := d.peek(header.FreeFormatLookahead)
		d.freeFormatBytes = header.InferFreeFormatSize(prefix)
		if d.freeFormatBytes == 0 {
			return nil, frameReadError(err)
		}
		framePrefix = prefix[:header.HeaderSize]
	}
	info, sideStart, err := header.Parse(framePrefix, d.freeFormatBytes)
	if err != nil {
		return nil, err
	}
	if info.Bytes < sideStart+info.SideInfoBytes() {
		return nil, fmt.Errorf("%w: frame too short for side information", ErrCorruptStream)
	}
	frame, err := d.peek(info.Bytes)
	if len(frame) != info.Bytes {
		return nil, frameReadError(err)
	}
	// Peek has buffered the whole frame. Discard does not overwrite it.
	_, _ = d.input.Discard(info.Bytes)
	return frame, nil
}

func frameReadError(err error) error {
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return fmt.Errorf("%w: invalid or incomplete Layer III frame", ErrCorruptStream)
}

// peek retains a terminal read error until the complete frames already in
// the buffer have been delivered. Peek itself clears the buffered error.
func (d *StreamDecoder) peek(window int) ([]byte, error) {
	if d.readErr != nil {
		data, _ := d.input.Peek(min(window, d.input.Buffered()))
		return data, d.readErr
	}
	data, err := d.input.Peek(window)
	d.readErr = err
	return data, err
}

func (d *StreamDecoder) convertBlock(samples int) bool {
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
