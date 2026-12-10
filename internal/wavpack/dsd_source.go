package wavpack

import (
	"context"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func wavPackDSDRate(baseRate int, multiplier byte) int {
	rate := uint64(baseRate) << (multiplier + 3)
	if rate > math.MaxUint32 || rate > math.MaxInt || !isSupportedDSDRate(int(rate)) {
		return 0
	}
	return int(rate)
}

func isSupportedDSDRate(rate int) bool {
	for _, family := range []int{44100, 48000} {
		for _, multiplier := range []int{64, 128, 256, 512, 1024} {
			if rate == family*multiplier {
				return true
			}
		}
	}
	return false
}

func dsdByteSize(format media.DSDFormat) (int64, error) {
	channels := len(format.Layout)
	if format.RateHz <= 0 || format.SampleCount < 0 || channels < 1 || channels > 32 {
		return 0, fmt.Errorf("%w: invalid WavPack DSD format", media.ErrUnsupported)
	}
	bytes := (format.SampleCount + 7) / 8
	if bytes > math.MaxInt64/int64(channels) {
		return 0, fmt.Errorf("%w: WavPack DSD size overflow", media.ErrUnsupported)
	}
	return bytes * int64(channels), nil
}

type wavPackDSDHeader struct {
	wavPackHeader
	totalChannels  int
	hasChannelInfo bool
	channelMask    uint32
	rate           int
	payload        DSDPayload
}

type wavPackDSDSource struct {
	ctx      context.Context
	input    io.Reader
	format   media.DSDFormat
	channels int
	remain   uint64
	position uint64
	data     []byte
	offset   int
	closed   bool
}

// OpenDSD opens a WavPack stream that holds raw or compressed DSD.
func OpenDSD(ctx context.Context, input io.Reader) (media.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, media.ErrUnsupported
	}
	block, err := readWavPackDSDBlock(input)
	if err != nil {
		return nil, fmt.Errorf("read WavPack DSD header: %w", err)
	}
	group, decoded, err := readWavPackDSDGroup(input, block, 0)
	if err != nil {
		return nil, fmt.Errorf("read WavPack DSD block group: %w", err)
	}
	if block.flags&wvDSD == 0 || block.total <= 0 ||
		block.total > math.MaxInt64/8 || group.totalChannels < 1 || group.totalChannels > 32 {
		return nil, fmt.Errorf("%w: unsupported WavPack DSD geometry", media.ErrUnsupported)
	}
	format := media.DSDFormat{
		RateHz: block.rate, SampleCount: int64(block.total * 8),
		Layout: audio.LayoutFromMask(group.totalChannels, group.channelMask),
	}
	if _, err := dsdByteSize(format); err != nil {
		return nil, err
	}
	return &wavPackDSDSource{
		ctx: ctx, input: input, format: format, channels: group.totalChannels,
		remain: uint64(block.total) * uint64(group.totalChannels), data: decoded,
	}, nil
}

func (s *wavPackDSDSource) DSDFormat() media.DSDFormat { return s.format }

func (s *wavPackDSDSource) Read(p []byte) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		return 0, nil
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	for s.offset == len(s.data) {
		if s.remain == 0 {
			return 0, io.EOF
		}
		block, decoded, err := readWavPackDSDGroup(s.input, wavPackDSDHeader{}, s.channels)
		if err != nil {
			return 0, err
		}
		if block.flags&wvDSD == 0 || block.total != s.format.SampleCount/8 ||
			block.rate != s.format.RateHz || block.totalChannels != s.channels || block.frames == 0 ||
			block.first != int64(s.position/uint64(s.channels)) {
			return 0, errWavPackDSD
		}
		s.data, s.offset = decoded, 0
	}
	remaining := uint64(len(s.data) - s.offset)
	if remaining > s.remain {
		return 0, errWavPackDSD
	}
	p = p[:min(len(p), int(min(s.remain, uint64(math.MaxInt))))]
	n := copy(p, s.data[s.offset:])
	s.offset += n
	s.remain -= uint64(n)
	s.position += uint64(n)
	return n, nil
}

func (s *wavPackDSDSource) Close() error {
	s.closed = true
	s.data = nil
	return nil
}

func readWavPackDSDBlock(input io.Reader) (wavPackDSDHeader, error) {
	block, err := readWavPackBlock(input)
	if err != nil {
		return wavPackDSDHeader{}, err
	}
	if block.flags&wvDSD == 0 {
		return wavPackDSDHeader{}, errWavPackDSD
	}
	if block.total < 0 {
		return wavPackDSDHeader{}, fmt.Errorf("%w: unknown WavPack sample count", media.ErrUnsupported)
	}
	h := wavPackDSDHeader{wavPackHeader: block.wavPackHeader, totalChannels: block.outputChannels()}
	if data := block.meta[wvChannels]; len(data) != 0 {
		if len(data) > 7 {
			return wavPackDSDHeader{}, fmt.Errorf("%w: invalid WavPack channel metadata", errWavPackDSD)
		}
		channels, streams, mask := wavPackChannelFields(data)
		if streams != 0 && channels > streams*2 {
			return wavPackDSDHeader{}, fmt.Errorf("%w: WavPack channel count %d exceeds %d streams", errWavPackDSD, channels, streams)
		}
		if channels < 1 || channels > 32 {
			return wavPackDSDHeader{}, fmt.Errorf("%w: unsupported WavPack channel count %d", media.ErrUnsupported, channels)
		}
		h.totalChannels, h.channelMask, h.hasChannelInfo = channels, mask, true
	}
	data := block.meta[wvDSDData]
	if len(data) <= 2 || data[0] > 31 || data[1] != 0 && data[1] != 1 && data[1] != 3 {
		return wavPackDSDHeader{}, fmt.Errorf("%w: missing or invalid DSD metadata", errWavPackDSD)
	}
	baseRate := wavPackRates[block.flags>>23&15]
	if custom := block.meta[wvCustomRate]; len(custom) == 3 || len(custom) == 4 {
		baseRate = wavPackRate(custom)
	}
	if baseRate == 0 {
		return wavPackDSDHeader{}, fmt.Errorf("%w: missing DSD base rate", errWavPackDSD)
	}
	h.rate = wavPackDSDRate(baseRate, data[0])
	if h.rate == 0 {
		return wavPackDSDHeader{}, audio.ErrUnsupportedSampleRate
	}
	h.payload = DSDPayload{
		Data: data[2:], Frames: uint32(block.frames), CRC: block.checksum, Mode: data[1],
		Channels: block.codedChannels(),
	}
	return h, nil
}

func readWavPackDSDGroup(input io.Reader, first wavPackDSDHeader, expectedChannels int) (wavPackDSDHeader, []byte, error) {
	var err error
	if first.size == 0 {
		first, err = readWavPackDSDBlock(input)
		if err != nil {
			return wavPackDSDHeader{}, nil, err
		}
	}
	if first.flags&wvDSD == 0 || first.frames == 0 || first.flags&wvStart == 0 {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	totalChannels := first.totalChannels
	if !first.hasChannelInfo {
		totalChannels = expectedChannels
		if totalChannels == 0 {
			totalChannels = first.outputChannels()
		}
	} else if expectedChannels != 0 && totalChannels != expectedChannels {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	if totalChannels < 1 || totalChannels > 32 {
		return wavPackDSDHeader{}, nil, fmt.Errorf("%w: unsupported WavPack channel count %d", media.ErrUnsupported, totalChannels)
	}
	blocks := []wavPackDSDHeader{first}
	channels := first.outputChannels()
	lastFlags := first.flags
	for lastFlags&wvEnd == 0 {
		block, err := readWavPackDSDBlock(input)
		if err != nil {
			return wavPackDSDHeader{}, nil, err
		}
		if block.flags&wvDSD == 0 || block.flags&wvStart != 0 ||
			block.total != first.total || block.rate != first.rate ||
			block.first != first.first || block.frames != first.frames ||
			block.hasChannelInfo && block.totalChannels != totalChannels {
			return wavPackDSDHeader{}, nil, errWavPackDSD
		}
		if len(blocks) >= totalChannels {
			return wavPackDSDHeader{}, nil, errWavPackDSD
		}
		blocks = append(blocks, block)
		channels += block.outputChannels()
		if channels > totalChannels {
			return wavPackDSDHeader{}, nil, errWavPackDSD
		}
		lastFlags = block.flags
	}
	if channels != totalChannels {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	first.totalChannels = totalChannels
	if uint64(first.frames)*uint64(totalChannels) > uint64(math.MaxInt) {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	var out []byte
	channelOffset := 0
	for _, block := range blocks {
		decoded, err := DecodeDSD(block.payload)
		if err != nil {
			return wavPackDSDHeader{}, nil, fmt.Errorf("WavPack DSD mode %d: %w", block.payload.Mode, err)
		}
		coded, output := block.codedChannels(), block.outputChannels()
		// A single decoded block already holds the whole interleaved group.
		if len(blocks) == 1 && coded == output {
			return first, decoded, nil
		}
		if out == nil {
			out = make([]byte, first.frames*totalChannels)
		}
		for sample := 0; sample < first.frames; sample++ {
			outOffset := sample*totalChannels + channelOffset
			dataOffset := sample * coded
			copy(out[outOffset:outOffset+coded], decoded[dataOffset:dataOffset+coded])
			if coded != output {
				out[outOffset+1] = decoded[dataOffset]
			}
		}
		channelOffset += output
	}
	return first, out, nil
}
