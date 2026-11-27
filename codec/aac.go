package codec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	mp4aac "github.com/Eyevinn/mp4ff/aac"
	aac "github.com/arabian9ts/aac-go"
	"github.com/arabian9ts/aac-go/adts"
	waxaudio "github.com/colespringer/waxflow/audio"
	waxaac "github.com/colespringer/waxflow/codec/aac"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	// An ADTS frame's length is 13 bits, including the header.
	maxADTSFrame = (1 << 13) - 1
	// Bound the work and the size of the compressed packet indexes.
	maxPackets       = 1 << 20
	maxMP4Box        = 4 << 20
	aacLCADTSProfile = mp4aac.AAClc - 1
	aac51Config      = 6
)

var errPacketLimit = errors.New("audio exceeds the compressed packet limit")

type aacDecoder struct {
	ctx            context.Context
	decoder        *aac.Decoder
	surround       *waxaac.Decoder
	format         PCMFormat
	planes         [][]int32
	surroundPlanes [6][]float32
	readPacket     func([]byte) ([]byte, error)
	packet         [maxADTSFrame]byte
	skip           int64
	remaining      int64
	count          int64
}

func newAACDecoder(ctx context.Context, rate, channels int) (*aacDecoder, error) {
	decoder, err := aac.NewDecoder()
	if err != nil {
		return nil, err
	}
	return &aacDecoder{
		ctx: ctx, decoder: decoder, remaining: -1, count: -1,
		format: PCMFormat{RateHz: rate, Layout: codecpcm.Layout(channels, 0), Encoding: pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: 16}},
	}, nil
}

func newAAC51Decoder(ctx context.Context, rate int) (*aacDecoder, error) {
	config := waxaac.Config{
		ObjectType: mp4aac.AAClc, SampleRate: rate,
		ChannelConfig: aac51Config, Channels: 6, FrameLength: aac.SamplesPerFrame,
	}
	format, err := config.Format()
	if err != nil {
		return nil, err
	}
	decoder, err := waxaac.NewDecoder(config, format)
	if err != nil {
		return nil, err
	}
	// WaxFlow reorders AAC's center-first bitstream into WAVE speaker order.
	return &aacDecoder{
		ctx: ctx, surround: decoder, remaining: -1, count: -1,
		format: PCMFormat{
			RateHz:   rate,
			Layout:   pcmformat.ChannelLayout{pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter, pcmformat.LFE, pcmformat.BackLeft, pcmformat.BackRight},
			Encoding: pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32},
		},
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
		return packet[:frame.FrameLength], nil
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
		return adts.Header{}, ErrUnsupportedFormat
	}
	return frame, nil
}

func (d *aacDecoder) PCMFormat() PCMFormat { return d.format.Clone() }

func (d *aacDecoder) Close() error {
	if d.surround != nil {
		d.surround.Release()
	}
	return nil
}

func (d *aacDecoder) FrameCount() (int64, bool) { return d.count, d.count >= 0 }

func (d *aacDecoder) NextBlock() (Block, error) {
	for {
		if err := d.ctx.Err(); err != nil {
			return Block{}, err
		}
		if d.remaining == 0 {
			return Block{}, io.EOF
		}
		packet, err := d.readPacket(d.packet[:])
		if err != nil {
			return Block{}, err
		}
		var block Block
		if d.surround != nil {
			block, err = d.decodeSurround(packet)
		} else {
			block, err = d.decodeADTS(packet)
		}
		if err != nil {
			return Block{}, err
		}
		if block.Frames() > 0 {
			return block, nil
		}
	}
}

func (d *aacDecoder) decodeADTS(packet []byte) (Block, error) {
	pcm, err := d.decoder.Decode(packet)
	if err != nil {
		return Block{}, err
	}
	if err := d.ctx.Err(); err != nil {
		return Block{}, err
	}
	channels := len(d.format.Layout)
	if d.decoder.Channels() != channels || len(pcm)%channels != 0 {
		return Block{}, errors.New("AAC audio format changed")
	}
	first, frames := d.presentationRange(len(pcm) / channels)
	if frames == 0 {
		return Block{}, nil
	}
	d.planes = resizePlanes(d.planes, channels, frames)
	pcm = pcm[first*channels:]
	for ch, dst := range d.planes {
		for i := range dst {
			dst[i] = int32(pcm[i*channels+ch])
		}
	}
	return Block{Int32: d.planes}, nil
}

func (d *aacDecoder) decodeSurround(packet []byte) (Block, error) {
	var block Block
	err := d.surround.Decode(packet, func(pcm *waxaudio.Buffer) error {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		first, frames := d.presentationRange(pcm.N)
		if frames > 0 {
			end := first + frames
			for ch := range d.surroundPlanes {
				d.surroundPlanes[ch] = pcm.ChanF(ch)[first:end:end]
			}
			block.Float32 = d.surroundPlanes[:]
		}
		return nil
	})
	return block, err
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
	input := &mp4Input{SectionReader: stream, remaining: 8 << 20}
	media, err := m4a.NewReader(input, m4a.WithMaxBoxBuffer(maxMP4Box), m4a.WithMaxSamples(maxPackets))
	if errors.Is(err, m4a.ErrSampleLimit) {
		return nil, fmt.Errorf("%w: %w", errPacketLimit, err)
	}
	if err != nil {
		return nil, err
	}
	info := media.Info()
	header, err := aacLCTransportHeader(info.ASC)
	if err != nil {
		return nil, err
	}
	rate := mp4aac.FrequencyTable[header.SamplingFrequencyIndex]
	payloadOffset := adts.HeaderSize
	var d *aacDecoder
	if header.ChannelConfiguration == aac51Config {
		d, err = newAAC51Decoder(ctx, rate)
		payloadOffset = 0
	} else {
		d, err = newAACDecoder(ctx, rate, int(header.ChannelConfiguration))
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
		d.skip = int64(frame)*aac.SamplesPerFrame + firstSample
		if frame != 0 {
			if err := media.SeekSample(0); err != nil {
				return nil, err
			}
		}
		if d.remaining <= int64(info.FrameCount)*aac.SamplesPerFrame-d.skip {
			d.count = d.remaining
		}
	}
	d.readPacket = func(packet []byte) ([]byte, error) {
		input.remaining = maxMP4Box
		n, err := media.ReadFrameInto(packet[payloadOffset:])
		if err != nil {
			return nil, err
		}
		if payloadOffset == 0 {
			return packet[:n], nil
		}
		header.FrameLength = n + adts.HeaderSize
		framing, err := adts.Build(header)
		if err != nil {
			return nil, err
		}
		copy(packet[:], framing)
		return packet[:header.FrameLength], nil
	}
	return d, nil
}

func aacLCTransportHeader(asc []byte) (adts.Header, error) {
	if len(asc) < 2 {
		return adts.Header{}, io.ErrUnexpectedEOF
	}
	// GASpecificConfig begins after the channel configuration. An explicit
	// sampling frequency adds three bytes before it. Refuse non-1024-sample
	// frames and streams that depend on a separate core coder.
	flagsByte := 1
	if (asc[0]&7)<<1|asc[1]>>7 == 15 {
		flagsByte += 3
	}
	if len(asc) <= flagsByte || asc[flagsByte]&0x06 != 0 {
		return adts.Header{}, ErrUnsupportedFormat
	}
	config, err := mp4aac.DecodeAudioSpecificConfig(bytes.NewReader(asc))
	if err != nil {
		return adts.Header{}, err
	}
	rate, known := mp4aac.ReverseFrequencies[config.SamplingFrequency]
	if !known || config.ObjectType != mp4aac.AAClc ||
		(!validADTSChannels(config.ChannelConfiguration) && config.ChannelConfiguration != aac51Config) {
		return adts.Header{}, ErrUnsupportedFormat
	}
	return adts.Header{
		Profile: aacLCADTSProfile, SamplingFrequencyIndex: rate,
		ChannelConfiguration: config.ChannelConfiguration, BufferFullness: 0x7ff,
	}, nil
}

func validADTSChannels(config byte) bool {
	return config == 1 || config == 2
}

func durationSamples(d time.Duration, rate int) int64 {
	seconds, fraction := d/time.Second, d%time.Second
	return int64(seconds)*int64(rate) + (int64(fraction)*int64(rate)+int64(time.Second)/2)/int64(time.Second)
}
