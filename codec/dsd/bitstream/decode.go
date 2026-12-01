package bitstream

import (
	"context"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/header"
	"github.com/BeatGlow/audio/dsp"
)

const dsdMaxPCMRate = 768000

type dsdDecimator interface {
	Process(dst, src [][]float64) (written, consumed int, err error)
	SeekFrame(frame int64, seekInput func(int64) error) error
}

type dsdDecoder struct {
	ctx                                   context.Context
	input                                 io.Reader
	info                                  dsdHeader
	format                                audio.Format
	frames, position                      int64
	byteCount, bytePosition, filterStart  uint64
	raw                                   []byte
	fir                                   []dsdFIR
	decimator                             dsdDecimator
	resampler                             *dsp.PlanarResampler
	translated, filtered, resampled, view audio.Buffer[float64]
	borrowedBlock                         any
	filteredStart, filteredEnd            int
}

// PCMDecoder reads native PCM from a DSD source.
type PCMDecoder interface {
	PCMFormat() audio.Format
	NextBlock() (any, error)
	Close() error
	BufferedInput() int
}

// OpenFile opens seekable DSD. The section starts at the container.
func OpenFile(ctx context.Context, input *io.SectionReader, container string, rate int) (PCMDecoder, error) {
	if container == header.WavPackFormat {
		return openWavPackPCM(ctx, input, rate)
	}
	info, err := readDSDHeader(input, input.Size(), container)
	if err != nil {
		return nil, err
	}
	if _, err := input.Seek(info.Data, io.SeekStart); err != nil {
		return nil, err
	}
	if info.Compressed {
		return openPackedDSDPCM(ctx, input, info, rate)
	}
	decoder, err := newDSDDecoder(ctx, input, info, rate)
	if err != nil {
		return nil, err
	}
	return &seekableDSD{dsdDecoder: decoder, input: input}, nil
}

// OpenStream opens forward-only DSD.
func OpenStream(ctx context.Context, input io.Reader, container string, rate int) (PCMDecoder, error) {
	if container == header.WavPackFormat {
		return openWavPackPCM(ctx, input, rate)
	}
	prefix := &dsdStreamHeader{input: input}
	info, err := readDSDHeader(prefix, math.MaxInt64, container)
	if err != nil {
		return nil, err
	}
	// The prefix reader has consumed through the data chunk header.
	if info.Compressed {
		return openPackedDSDPCM(ctx, input, info, rate)
	}
	return newDSDDecoder(ctx, input, info, rate)
}

// The header parsers read in order and skip unknown chunks. Advance through
// those chunks on streams without retaining their payloads.
type dsdStreamHeader struct {
	input  io.Reader
	offset int64
}

func (r *dsdStreamHeader) ReadAt(p []byte, offset int64) (int, error) {
	if offset < r.offset {
		return 0, audio.ErrSeekRequired
	}
	if offset > r.offset {
		if skipped, err := io.CopyN(io.Discard, r.input, offset-r.offset); err != nil {
			r.offset += skipped
			return 0, err
		}
	}
	n, err := io.ReadFull(r.input, p)
	r.offset = offset + int64(n)
	return n, err
}

func newDSDDecoder(ctx context.Context, input io.Reader, info dsdHeader, rate int) (*dsdDecoder, error) {
	familyRate := 88200
	if info.Rate%48000 == 0 {
		familyRate = 96000
	}
	if rate == 0 {
		rate = familyRate
	}
	if rate > dsdMaxPCMRate {
		return nil, fmt.Errorf("%w: DSD PCM output at %d Hz", audio.ErrUnsupportedSampleRate, rate)
	}
	channels := len(info.layout)
	const dsdPassband = 30000
	decimator, err := newDSDDecimator(info.Rate/8, familyRate, dsdPassband, channels)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedSampleRate, err)
	}
	// Calculate the extent once from the original one-bit sample count.
	inputRate, outputRate := uint64(info.Rate), uint64(rate)
	frames := info.Samples/inputRate*outputRate + header.CeilDiv(info.Samples%inputRate*outputRate, inputRate)
	decoder := &dsdDecoder{
		ctx: ctx, input: input, info: info, frames: int64(frames),
		format: audio.Format{
			RateHz: rate, Layout: info.layout,
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
		},
		byteCount:  header.CeilDiv(info.Samples, 8),
		raw:        make([]byte, header.DSFBlockBytes*channels),
		fir:        make([]dsdFIR, channels),
		decimator:  decimator,
		translated: newDSDPlanes(channels, header.DSFBlockBytes),
		// At most one frame for every four translated bytes. Leave a
		// spare slot so Process consumes every byte, even at a block edge.
		filtered: newDSDPlanes(channels, header.DSFBlockBytes/4+1),
		view:     make(audio.Buffer[float64], channels),
	}
	// Reuse the boxed slice header as well as the borrowed planes.
	decoder.borrowedBlock = decoder.view
	for i := range decoder.fir {
		decoder.fir[i].reset(info.LSBFirst)
	}
	if rate != familyRate {
		// At lower output rates, preserve the same fraction of Nyquist
		// as the general PCM resampler, including 20 kHz at 44.1 kHz.
		passband := min(dsdPassband, rate*200/441)
		decoder.resampler, err = dsp.NewPlanarResampler(familyRate, rate, passband, channels)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedSampleRate, err)
		}
		decoder.resampled = newDSDPlanes(channels, header.DSFBlockBytes/4)
	}
	return decoder, nil
}

func newDSDDecimator(inputRate, outputRate, passband, channels int) (dsdDecimator, error) {
	if channels == 2 {
		// The stereo DSP filter uses the available SIMD convolution.
		filter, err := dsp.NewDecimator(dsp.DecimationProfile{
			InputHz: inputRate, OutputHz: outputRate, PassbandHz: passband,
		})
		if err == nil {
			return &stereoDSDDecimator{
				Decimator: filter,
				input:     make([]dsp.Stereo, header.DSFBlockBytes),
				output:    make([]dsp.Stereo, header.DSFBlockBytes/4+1),
			}, nil
		}
	}
	return dsp.NewPlanarResampler(inputRate, outputRate, passband, channels)
}

type stereoDSDDecimator struct {
	*dsp.Decimator
	input, output []dsp.Stereo
}

func (d *stereoDSDDecimator) Process(dst, src [][]float64) (int, int, error) {
	input := d.input[:len(src[0])]
	for i := range input {
		input[i] = dsp.Stereo{float32(src[0][i]), float32(src[1][i])}
	}
	written := d.Decimator.Process(d.output, input)
	for i, frame := range d.output[:written] {
		dst[0][i], dst[1][i] = float64(frame[0]), float64(frame[1])
	}
	return written, len(input), nil
}

func newDSDPlanes(channels, frames int) audio.Buffer[float64] {
	buffer := make(audio.Buffer[float64], channels)
	data := make([]float64, channels*frames)
	for ch := range buffer {
		buffer[ch] = data[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	return buffer
}

func (d *dsdDecoder) PCMFormat() audio.Format   { return d.format.Clone() }
func (d *dsdDecoder) BufferedInput() int        { return 0 }
func (d *dsdDecoder) Close() error              { return nil }
func (d *dsdDecoder) FrameCount() (int64, bool) { return d.frames, true }

func (d *dsdDecoder) NextBlock() (any, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.position == d.frames {
		return nil, io.EOF
	}
	output := d.filtered
	read := d.nextFiltered
	if d.resampler != nil {
		output, read = d.resampled, d.nextResampled
	}
	frames, err := read()
	if frames == 0 {
		return nil, err
	}
	frames = int(min(int64(frames), d.frames-d.position))
	for ch := range d.view {
		d.view[ch] = output[ch][:frames:frames]
	}
	d.position += int64(frames)
	return d.borrowedBlock, err
}

func (d *dsdDecoder) nextFiltered() (int, error) {
	for d.bytePosition < d.byteCount {
		if err := d.ctx.Err(); err != nil {
			return 0, err
		}
		count := int(min(header.DSFBlockBytes, d.byteCount-d.bytePosition))
		size := count * len(d.fir)
		if d.info.Blocked {
			size = len(d.raw)
		}
		if _, err := io.ReadFull(d.input, d.raw[:size]); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		skip := int(min(d.filterStart-d.bytePosition, uint64(count)))
		d.bytePosition += uint64(count)
		d.filterStart = max(d.filterStart, d.bytePosition)
		d.translate(count, skip)
		written, _, err := d.decimator.Process(d.filtered, d.view)
		if written != 0 || err != nil {
			return written, err
		}
	}
	return 0, io.EOF
}

func (d *dsdDecoder) translate(count, skip int) {
	rawStride, channelStride := len(d.fir), 1
	if d.info.Blocked {
		rawStride, channelStride = 1, header.DSFBlockBytes
	}
	partial := d.info.Samples % 8
	if d.bytePosition == d.byteCount && partial != 0 {
		mask, silence := byte(0xff<<(8-partial)), byte(dsdSilence)
		if d.info.LSBFirst {
			mask, silence = bits.Reverse8(mask), bits.Reverse8(silence)
		}
		for ch := range d.fir {
			i := ch*channelStride + (count-1)*rawStride
			d.raw[i] = d.raw[i]&mask | silence&^mask
		}
	}
	for ch := range d.fir {
		dst := d.translated[ch][:count]
		d.fir[ch].translate(dst, d.raw[ch*channelStride:], rawStride, d.info.LSBFirst)
		d.view[ch] = dst[skip:]
	}
}

func (d *dsdDecoder) nextResampled() (int, error) {
	for {
		for ch := range d.view {
			d.view[ch] = d.filtered[ch][d.filteredStart:d.filteredEnd]
		}
		written, consumed, err := d.resampler.Process(d.resampled, d.view)
		d.filteredStart += consumed
		if written != 0 || err != nil {
			return written, err
		}
		n, err := d.nextFiltered()
		if err != nil {
			return 0, err
		}
		d.filteredStart, d.filteredEnd = 0, n
	}
}

type seekableDSD struct {
	*dsdDecoder
	input io.ReadSeeker
}

func (d *seekableDSD) SeekFrame(frame int64) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if frame < 0 || frame > d.frames {
		return fmt.Errorf("DSD frame %d outside source", frame)
	}
	if frame == d.frames {
		d.position = frame
		return nil
	}
	seek := d.seekFiltered
	if d.resampler != nil {
		seek = func(frame int64) error {
			return d.resampler.SeekFrame(frame, d.seekFiltered)
		}
	}
	if err := seek(frame); err != nil {
		return err
	}
	d.position = frame
	d.filteredStart, d.filteredEnd = 0, 0
	return nil
}

func (d *seekableDSD) seekFiltered(frame int64) error {
	return d.decimator.SeekFrame(frame, d.seekTranslated)
}

func (d *seekableDSD) seekTranslated(frame int64) error {
	start := max(frame-dsdFIRPreroll, 0)
	if d.info.Blocked {
		start -= start % header.DSFBlockBytes
	}
	offset := d.info.Data + start*int64(len(d.fir))
	if _, err := d.input.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	for i := range d.fir {
		d.fir[i].reset(d.info.LSBFirst)
	}
	d.bytePosition, d.filterStart = uint64(start), uint64(frame)
	return nil
}
