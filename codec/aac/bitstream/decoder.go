// Package bitstream decodes AAC packets and transports.
package bitstream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	mp4aac "github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	"github.com/BeatGlow/audio/codec/aac/config"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/m4a"
)

const (
	// An ADTS frame's length is 13 bits, including the header.
	maxADTSFrame = adts.MaxFrameLength

	// Bound the work and the size of the compressed packet indexes.

	aacLCADTSProfile = mp4aac.AAClc - 1
	aac51Config      = 6
)

var errPacketLimit = errors.New("audio exceeds the compressed packet limit")

type aacFloatDecoder interface {
	PCMFormat() audio.Format
	Decode([]byte) (audio.Buffer[float32], error)
}

// Decoder reads and decodes packets from an AAC stream.
type Decoder struct {
	ctx        context.Context
	integer    *LCDecoder
	floating   aacFloatDecoder
	format     audio.Format
	planes     [][]int32
	block      any // Holds the decoder-owned plane headers across fixed-format packets.
	readPacket func([]byte) ([]byte, error)
	adtsBuffer *bufio.Reader
	packet     [maxADTSFrame]byte
	skip       int64
	remaining  int64
	count      int64
}

// LCDecoder decodes AAC-LC packets and checks for unsupported embedded SBR.
type LCDecoder struct {
	*aaclc.Decoder
}

func (d *LCDecoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	block, err := d.Decoder.Decode(packet)
	for _, extension := range d.Extensions() {
		switch extension.Data[0] >> 4 {
		case 13, 14:
			return nil, fmt.Errorf("%w: %w: embedded SBR in AAC-LC", audio.ErrUnsupportedFormat, errors.ErrUnsupported)
		}
	}
	return block, err
}

func newAACLCStream(ctx context.Context, core *aaclc.Decoder) *Decoder {
	decoder := &LCDecoder{Decoder: core}
	d := &Decoder{
		ctx:       ctx,
		remaining: -1,
		count:     -1,
		format:    decoder.PCMFormat(),
	}
	if len(d.format.Layout) <= 2 {
		d.integer = decoder
		d.format.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	} else {
		d.floating = decoder
	}
	return d
}

// OpenADTS decodes a stream of ADTS AAC-LC frames.
func OpenADTS(ctx context.Context, stream io.Reader) (*Decoder, error) {
	input := bufio.NewReaderSize(stream, maxADTSFrame)
	prefix, err := input.Peek(adts.HeaderSize)
	if err != nil {
		return nil, err
	}
	header, err := parseADTS(prefix)
	if err != nil {
		return nil, err
	}
	rate := mp4aac.FrequencyTable[header.SamplingFrequencyIndex]
	core, err := aaclc.NewDecoder(rate, int(header.ChannelConfiguration))
	if err != nil {
		return nil, err
	}
	d := newAACLCStream(ctx, core)
	d.adtsBuffer = input
	var packets int
	d.readPacket = func(packet []byte) ([]byte, error) {
		if _, err := io.ReadFull(input, packet[:adts.HeaderSize]); err != nil {
			return nil, err
		}
		if packets == m4a.SampleLimit {
			return nil, errPacketLimit
		}
		frame, err := parseADTS(packet[:adts.HeaderSize])
		if err != nil {
			return nil, err
		}
		if frame.SamplingFrequencyIndex != header.SamplingFrequencyIndex || frame.ChannelConfiguration != header.ChannelConfiguration {
			return nil, errors.New("ADTS audio format changed")
		}
		if _, err := io.ReadFull(input, packet[adts.HeaderSize:frame.FrameLength]); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		packets++
		return packet[frame.PayloadOffset():frame.FrameLength], nil
	}
	return d, nil
}

func parseADTS(data []byte) (adts.Header, error) {
	frame, err := adts.Parse(data)
	if err != nil {
		return adts.Header{}, err
	}
	if frame.Profile != aacLCADTSProfile || frame.NumRawDataBlocks != 0 ||
		!validAACLCChannels(frame.ChannelConfiguration) ||
		frame.FrameLength <= frame.PayloadOffset() {
		return adts.Header{}, audio.ErrUnsupportedFormat
	}
	return frame, nil
}

func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

func (d *Decoder) Close() error { return nil }

func (d *Decoder) FrameCount() (int64, bool) { return d.count, d.count >= 0 }

func (d *Decoder) NextBlock() (any, error) {
	for {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		if d.remaining == 0 {
			return nil, io.EOF
		}
		packet, err := d.readPacket(d.packet[:])
		if err != nil {
			return nil, err
		}
		var block any
		if d.floating != nil {
			block, err = d.decodeFloat(packet)
		} else {
			block, err = d.decodeLC(packet)
		}
		if err != nil {
			return nil, err
		}
		if frames, ok := block.(interface{ Frames() int }); ok && frames.Frames() > 0 {
			return block, nil
		}
	}
}

func (d *Decoder) decodeLC(packet []byte) (any, error) {
	pcm, err := d.integer.Decode(packet)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	first, frames := d.presentationRange(pcm.Frames())
	if frames == 0 {
		return nil, nil
	}
	d.planes = resizePlanes(d.planes, len(pcm), frames)
	for ch, dst := range d.planes {
		for i, sample := range pcm[ch][first : first+frames] {
			value := math.Round(float64(sample) * 32768)
			dst[i] = int32(max(-32768, min(32767, value)))
		}
	}
	if d.block == nil {
		d.block = audio.Buffer[int32](d.planes)
	}
	return d.block, nil
}

func (d *Decoder) decodeFloat(packet []byte) (any, error) {
	block, err := d.floating.Decode(packet)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	first, frames := d.presentationRange(block.Frames())
	if frames == 0 {
		return nil, nil
	}
	if d.block == nil {
		d.block = make(audio.Buffer[float32], len(block))
	}
	out := d.block.(audio.Buffer[float32])
	end := first + frames
	for ch, plane := range block {
		out[ch] = plane[first:end:end]
	}
	return d.block, nil
}

func (d *Decoder) presentationRange(samples int) (first, frames int) {
	skip := min(int64(samples), d.skip)
	d.skip -= skip
	count := int64(samples) - skip
	if d.remaining >= 0 {
		count = min(count, d.remaining)
		d.remaining -= count
	}
	return int(skip), int(count)
}

// OpenMP4 opens a progressive or fragmented AAC track.
func OpenMP4(ctx context.Context, stream *io.SectionReader) (*Decoder, error) {
	decoder, err := openProgressiveAAC(ctx, stream)
	if !errors.Is(err, audio.ErrUnsupportedFormat) {
		return decoder, err
	}
	if _, err := stream.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	input := &m4a.BoundedInput{
		SectionReader: stream,
		Remaining:     m4a.MetadataReadLimit,
	}
	media, err := m4a.NewReader(input, m4a.WithMaxBoxBuffer(m4a.MetadataReadLimit), m4a.WithMaxSamples(m4a.SampleLimit))
	if errors.Is(err, m4a.ErrSampleLimit) {
		return nil, fmt.Errorf("%w: %w", errPacketLimit, err)
	}
	if err != nil {
		return nil, err
	}
	info := media.Info()
	config, err := config.ParseASC(info.ASC)
	if err != nil {
		return nil, FormatError(err)
	}
	readPacket := func(packet []byte) ([]byte, error) {
		input.Remaining = m4a.PacketReadLimit
		n, err := media.ReadFrameInto(packet)
		if err != nil {
			return nil, err
		}
		return packet[:n], nil
	}
	var core *aaclc.Decoder
	if config.SBR != 1 {
		core, err = heaac.NewCoreDecoder(config)
		if err != nil {
			return nil, FormatError(err)
		}
	}
	if config.SBR < 0 && info.FrameCount > 0 {
		if err := probeAACExtension(readPacket, config, core, info.FrameCount); err != nil {
			return nil, err
		}
		if err := media.SeekSample(0); err != nil {
			return nil, err
		}
	}
	if config.SBR == 1 {
		d, err := openMP4HEAAC(ctx, media, config, info, core)
		if err != nil {
			return nil, err
		}
		d.readPacket = readPacket
		return d, nil
	}
	d, err := openMP4AACLC(ctx, media, info, core)
	if err != nil {
		return nil, err
	}
	limit := maxADTSFrame
	if d.floating == nil {
		limit -= adts.HeaderSize
	}
	d.readPacket = func(packet []byte) ([]byte, error) {
		return readPacket(packet[:limit])
	}
	return d, nil
}

func openMP4AACLC(ctx context.Context, media *m4a.Reader, info m4a.Info, core *aaclc.Decoder) (*Decoder, error) {
	d := newAACLCStream(ctx, core)
	if info.Duration > 0 {
		d.remaining = durationSamples(info.Duration, info.SampleRate)
		frame, firstSample, err := media.SeekTime(0)
		if err != nil {
			return nil, err
		}
		d.skip = int64(frame)*aaclc.SamplesPerFrame + firstSample
		if frame != 0 {
			if err := media.SeekSample(0); err != nil {
				return nil, err
			}
		}
		if d.remaining <= int64(info.FrameCount)*aaclc.SamplesPerFrame-d.skip {
			d.count = d.remaining
		}
	}
	return d, nil
}

func openMP4HEAAC(
	ctx context.Context,
	media *m4a.Reader,
	config *config.ASC,
	info m4a.Info,
	core *aaclc.Decoder,
) (*Decoder, error) {
	d, err := newMP4HEAAC(ctx, config, core)
	if err != nil {
		return nil, err
	}
	rate := d.format.RateHz
	framesPerPacket := aaclc.SamplesPerFrame * (rate / config.SamplingFrequency)
	available := int64(info.FrameCount) * int64(framesPerPacket)
	var skip int64
	remaining := available
	if info.Duration > 0 || info.HasEditList {
		skip, remaining, err = media.PresentationFramesAt(rate)
		if err != nil {
			return nil, err
		}
		remaining = min(remaining, max(0, available-skip))
	}
	d.skip, d.remaining, d.count = skip, remaining, remaining
	return d, nil
}

func newMP4HEAAC(ctx context.Context, config *config.ASC, core *aaclc.Decoder) (*Decoder, error) {
	// ISO/IEC 14496-3 section 1.6.6 reserves two output channels for a
	// mono SBR core with unspecified PS.
	if config.AllowsImplicitPS() {
		config.PS = 1
	}
	decoder, err := NewPacketDecoder(config, core)
	if err != nil {
		return nil, err
	}
	return &Decoder{ctx: ctx, floating: decoder, format: decoder.PCMFormat()}, nil
}

func probeAACExtension(
	readPacket func([]byte) ([]byte, error),
	config *config.ASC,
	probe *aaclc.Decoder,
	packets int,
) error {
	// PCMFormat is fixed at open. Use a bounded lead-in to distinguish LC
	// from implicit SBR before exposing the output sample rate.
	const probePackets = 16
	var buffer [maxADTSFrame]byte
	for range min(probePackets, packets) {
		packet, err := readPacket(buffer[:])
		if err != nil {
			return err
		}
		present, err := probe.ProbeSBR(packet)
		if present {
			config.SBR = 1
			config.ExtensionSamplingFrequency = 2 * config.SamplingFrequency
			// ISO/IEC 14496-3 section 1.6.5.3 allows downsampled output
			// when a dual-rate output exceeds the supported 48 kHz level.
			if config.ExtensionSamplingFrequency > 48000 {
				config.ExtensionSamplingFrequency = config.SamplingFrequency
			}
			break
		}
		if err != nil {
			break // let the selected decoder report unsupported or corrupt AAC
		}
	}
	return nil
}

func validAACLCChannels(config byte) bool {
	return config >= 1 && config <= aac51Config
}

func durationSamples(d time.Duration, rate int) int64 {
	seconds, fraction := d/time.Second, d%time.Second
	return int64(seconds)*int64(rate) + (int64(fraction)*int64(rate)+int64(time.Second)/2)/int64(time.Second)
}

// BufferedInput reports how many bytes of the ADTS stream remain buffered.
func (d *Decoder) BufferedInput() int {
	if d.adtsBuffer == nil {
		return 0
	}
	return d.adtsBuffer.Buffered()
}

func resizePlanes[T int32 | float32 | float64](planes [][]T, channels, frames int) [][]T {
	if len(planes) == 0 {
		planes = make([][]T, channels)
	}
	for ch := range planes {
		if cap(planes[ch]) < frames {
			planes[ch] = make([]T, frames)
		} else {
			planes[ch] = planes[ch][:frames]
		}
	}
	return planes
}
