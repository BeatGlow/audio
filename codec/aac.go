package codec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/BeatGlow/audio"

	mp4aac "github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio/internal/aaclc"

	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/heaac/adts"
	"github.com/BeatGlow/audio/internal/m4a"
)

const (
	// An ADTS frame's length is 13 bits, including the header.
	maxADTSFrame = adts.MaxFrameLength

	// Bound the work and the size of the compressed packet indexes.
	maxPackets       = 1 << 20
	maxMP4Metadata   = 8 << 20
	maxMP4PacketRead = 4 << 20
	aacLCADTSProfile = mp4aac.AAClc - 1
	aac51Config      = 6
)

var errPacketLimit = errors.New("audio exceeds the compressed packet limit")

type aacFloatDecoder interface {
	PCMFormat() audio.Format
	Decode([]byte) (audio.Buffer[float32], error)
}

type aacDecoder struct {
	ctx        context.Context
	decoder    *heaac.Decoder
	floating   aacFloatDecoder
	format     audio.Format
	planes     [][]int32
	readPacket func([]byte) ([]byte, error)
	adtsBuffer *bufio.Reader
	packet     [maxADTSFrame]byte
	skip       int64
	remaining  int64
	count      int64
}

func newAACDecoder(ctx context.Context, rate, channels int) (*aacDecoder, error) {
	decoder, err := heaac.NewDecoder(&heaac.ASC{
		ObjectType:           mp4aac.AAClc,
		SamplingFrequency:    rate,
		ChannelConfiguration: channels,
	})
	if err != nil {
		return nil, err
	}
	return &aacDecoder{
		ctx:       ctx,
		decoder:   decoder,
		remaining: -1,
		count:     -1,
		format: audio.Format{
			RateHz: rate,
			Layout: audio.LayoutFromMask(channels, 0),
			Encoding: audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 16,
			},
		},
	}, nil
}

func newAAC51Decoder(ctx context.Context, rate int) (*aacDecoder, error) {
	decoder, err := aaclc.NewDecoder(rate)
	if err != nil {
		return nil, err
	}
	return &aacDecoder{
		ctx:       ctx,
		floating:  decoder,
		remaining: -1,
		count:     -1,
		format:    decoder.PCMFormat(),
	}, nil
}

func openADTS(ctx context.Context, stream io.Reader) (*aacDecoder, error) {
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
	d, err := newAACDecoder(ctx, rate, int(header.ChannelConfiguration))
	if err != nil {
		return nil, err
	}
	d.adtsBuffer = input
	var packets int
	d.readPacket = func(packet []byte) ([]byte, error) {
		if packets == maxPackets {
			return nil, errPacketLimit
		}
		if _, err := io.ReadFull(input, packet[:adts.HeaderSize]); err != nil {
			return nil, err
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
		!validADTSChannels(frame.ChannelConfiguration) ||
		frame.FrameLength <= frame.PayloadOffset() {
		return adts.Header{}, audio.ErrUnsupportedFormat
	}
	return frame, nil
}

func (d *aacDecoder) PCMFormat() audio.Format { return d.format.Clone() }

func (d *aacDecoder) Close() error { return nil }

func (d *aacDecoder) FrameCount() (int64, bool) { return d.count, d.count >= 0 }

func (d *aacDecoder) NextBlock() (any, error) {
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
		if blockFrames(block) > 0 {
			return block, nil
		}
	}
}

func (d *aacDecoder) decodeLC(packet []byte) (audio.Buffer[int32], error) {
	pcm, err := d.decoder.DecodeLCAU(packet)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	channels := len(d.format.Layout)
	if d.decoder.OutputChannels() != channels || len(pcm)%channels != 0 {
		return nil, errors.New("AAC audio format changed")
	}
	first, frames := d.presentationRange(len(pcm) / channels)
	if frames == 0 {
		return nil, nil
	}
	d.planes = resizePlanes(d.planes, channels, frames)
	pcm = pcm[first*channels:]
	for ch, dst := range d.planes {
		for i := range dst {
			dst[i] = int32(pcm[i*channels+ch])
		}
	}
	return audio.Buffer[int32](d.planes), nil
}

func (d *aacDecoder) decodeFloat(packet []byte) (audio.Buffer[float32], error) {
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
	end := first + frames
	for ch, plane := range block {
		block[ch] = plane[first:end:end]
	}
	return block, nil
}

func (d *aacDecoder) presentationRange(samples int) (first, frames int) {
	skip := min(int64(samples), d.skip)
	d.skip -= skip
	count := int64(samples) - skip
	if d.remaining >= 0 {
		count = min(count, d.remaining)
		d.remaining -= count
	}
	return int(skip), int(count)
}

// Bound metadata and sample reads before the MP4 reader can accumulate a
// file-declared payload. The source checks cancellation on each read.
type mp4Input struct {
	*io.SectionReader
	remaining int64
}

func (r *mp4Input) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, errors.New("MP4 decoder read limit exceeded")
	}
	n, err := r.SectionReader.Read(p[:min(int64(len(p)), r.remaining)])
	r.remaining -= int64(n)
	return n, err
}

func openMP4AAC(ctx context.Context, stream *io.SectionReader) (*aacDecoder, error) {
	input := &mp4Input{
		SectionReader: stream,
		remaining:     maxMP4Metadata,
	}
	media, err := m4a.NewReader(input, m4a.WithMaxBoxBuffer(maxMP4Metadata), m4a.WithMaxSamples(maxPackets))
	if errors.Is(err, m4a.ErrSampleLimit) {
		return nil, fmt.Errorf("%w: %w", errPacketLimit, err)
	}
	if err != nil {
		return nil, err
	}
	info := media.Info()
	config, err := heaac.ParseASC(info.ASC)
	if err != nil {
		return nil, aacFormatError(err)
	}
	readPacket := func(packet []byte) ([]byte, error) {
		input.remaining = maxMP4PacketRead
		n, err := media.ReadFrameInto(packet)
		if err != nil {
			return nil, err
		}
		return packet[:n], nil
	}
	if config.SBR < 0 && info.FrameCount > 0 {
		if err := probeMP4SBR(media, readPacket, config, info.FrameCount); err != nil {
			return nil, err
		}
	}
	if config.SBR == 1 {
		d, err := openMP4HEAAC(ctx, media, config, info)
		if err != nil {
			return nil, err
		}
		d.readPacket = readPacket
		return d, nil
	}
	d, err := openMP4AACLC(ctx, media, info)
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

func openMP4AACLC(ctx context.Context, media *m4a.Reader, info m4a.Info) (*aacDecoder, error) {
	rate, channels, err := aacLCConfig(info.ASC)
	if err != nil {
		return nil, err
	}
	var d *aacDecoder
	if channels == aac51Config {
		d, err = newAAC51Decoder(ctx, rate)
	} else {
		d, err = newAACDecoder(ctx, rate, channels)
	}
	if err != nil {
		return nil, err
	}
	if info.Duration > 0 {
		d.remaining = durationSamples(info.Duration, info.SampleRate)
		frame, firstSample, err := media.SeekTime(0)
		if err != nil {
			return nil, err
		}
		d.skip = int64(frame)*heaac.SamplesPerFrame + firstSample
		if frame != 0 {
			if err := media.SeekSample(0); err != nil {
				return nil, err
			}
		}
		if d.remaining <= int64(info.FrameCount)*heaac.SamplesPerFrame-d.skip {
			d.count = d.remaining
		}
	}
	return d, nil
}

func openMP4HEAAC(ctx context.Context, media *m4a.Reader, config *heaac.ASC, info m4a.Info) (*aacDecoder, error) {
	// ISO/IEC 14496-3 section 1.6.6 reserves two output channels for a
	// mono SBR core with unspecified PS. The engine duplicates the mono
	// plane until it encounters PS data.
	if config.AllowsImplicitPS() {
		config.PS = 1
	}
	decoder, err := newAACPacketDecoder(config)
	if err != nil {
		return nil, err
	}
	format := decoder.PCMFormat()
	framesPerPacket := heaac.SamplesPerFrame * (format.RateHz / config.SamplingFrequency)
	available := int64(info.FrameCount) * int64(framesPerPacket)
	var skip int64
	remaining := available
	if info.Duration > 0 || info.HasEditList {
		skip, remaining, err = media.PresentationFramesAt(format.RateHz)
		if err != nil {
			return nil, err
		}
		remaining = min(remaining, max(0, available-skip))
	}
	return &aacDecoder{
		ctx: ctx, floating: decoder, format: format,
		skip: skip, remaining: remaining, count: remaining,
	}, nil
}

func probeMP4SBR(media *m4a.Reader, readPacket func([]byte) ([]byte, error), config *heaac.ASC, packets int) error {
	probe, err := heaac.NewDecoder(config)
	if err != nil {
		// Keep decoder selection and error reporting for the existing LC path.
		return nil
	}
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
	return media.SeekSample(0)
}

func aacLCConfig(asc []byte) (rate, channels int, err error) {
	if len(asc) < 2 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	// GASpecificConfig begins after the channel configuration. An explicit
	// sampling frequency adds three bytes before it. Refuse non-1024-sample
	// frames and streams that depend on a separate core coder.
	flagsByte := 1
	if (asc[0]&7)<<1|asc[1]>>7 == 15 {
		flagsByte += 3
	}
	if len(asc) <= flagsByte || asc[flagsByte]&0x06 != 0 {
		return 0, 0, audio.ErrUnsupportedFormat
	}
	config, err := mp4aac.DecodeAudioSpecificConfig(bytes.NewReader(asc))
	if err != nil {
		return 0, 0, err
	}
	_, known := mp4aac.ReverseFrequencies[config.SamplingFrequency]
	if !known || config.ObjectType != mp4aac.AAClc ||
		(!validADTSChannels(config.ChannelConfiguration) && config.ChannelConfiguration != aac51Config) {
		return 0, 0, audio.ErrUnsupportedFormat
	}
	return config.SamplingFrequency, int(config.ChannelConfiguration), nil
}

func validADTSChannels(config byte) bool {
	return config == 1 || config == 2
}

func durationSamples(d time.Duration, rate int) int64 {
	seconds, fraction := d/time.Second, d%time.Second
	return int64(seconds)*int64(rate) + (int64(fraction)*int64(rate)+int64(time.Second)/2)/int64(time.Second)
}
