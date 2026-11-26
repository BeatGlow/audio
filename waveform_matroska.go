package audio

import (
	"context"
	"errors"
	"io"

	waxaudio "github.com/colespringer/waxflow/audio"
	"github.com/colespringer/waxflow/codec"
	"github.com/colespringer/waxflow/codec/aac"
	"github.com/colespringer/waxflow/codec/flac"
	"github.com/colespringer/waxflow/codec/opus"
	"github.com/colespringer/waxflow/codec/pcm"
	"github.com/colespringer/waxflow/container"
	"github.com/colespringer/waxflow/container/mka"
)

const (
	maxWaveformMatroskaRead   = 16 << 20
	maxWaveformMatroskaPacket = 1 << 20
)

// A packet read can traverse unrelated tracks. Bound the number of bytes read
// before the demuxer returns, including its initial metadata probe.
type waveformMatroskaInput struct {
	io.ReaderAt
	prefix    []byte
	remaining int64
}

func (r *waveformMatroskaInput) ReadAt(data []byte, offset int64) (int, error) {
	if int64(len(data)) > r.remaining {
		return 0, errors.New("matroska waveform read limit exceeded")
	}
	var cached int
	if offset < int64(len(r.prefix)) {
		cached = copy(data, r.prefix[offset:])
		data, offset = data[cached:], offset+int64(cached)
	}
	if len(data) == 0 {
		return cached, nil
	}
	n, err := r.ReaderAt.ReadAt(data, offset)
	r.remaining -= int64(n)
	return cached + n, err
}

func measureMatroska(ctx context.Context, stream *io.SectionReader, wave *fileWaveform) error {
	prefix, err := inspectMatroskaHeader(stream)
	if err != nil {
		return err
	}
	input := &waveformMatroskaInput{ReaderAt: stream, prefix: prefix, remaining: maxWaveformMatroskaRead}
	demuxer, err := mka.NewDemuxer(io.NewSectionReader(input, 0, stream.Size()), &container.DemuxerOptions{Strict: true})
	if err != nil {
		return err
	}
	track := demuxer.Tracks()[0]
	decoder, err := matroskaWaveformDecoder(track)
	if err != nil {
		return err
	}
	if releaser, ok := decoder.(codec.Releaser); ok {
		defer releaser.Release()
	}

	skip := track.Delay
	packetFrames := int64(-1)
	mix := waveformMix(track.Fmt.Channels, uint32(track.Fmt.Layout), false)
	consume := func(pcm *waxaudio.Buffer) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		frames := int64(pcm.N)
		if packetFrames >= 0 {
			frames = min(frames, packetFrames)
			packetFrames -= frames
		}
		first := min(skip, frames)
		skip -= first
		addMatroskaPeaks(wave, pcm, mix, int(first), int(frames))
		return nil
	}
	var packet container.Packet
	for range maxWaveformPackets {
		if err := ctx.Err(); err != nil {
			return err
		}
		input.remaining = maxWaveformMatroskaRead
		if err := demuxer.ReadPacket(&packet); err != nil {
			if err == io.EOF {
				packetFrames = -1
				return decoder.Drain(consume)
			}
			return err
		}
		if len(packet.Data) > maxWaveformMatroskaPacket {
			return errWaveformPacketLimit
		}
		packetFrames = -1
		if packet.Padding > 0 {
			packetFrames = max(0, packet.Dur-packet.Padding)
		}
		if err := decoder.Decode(packet.Data, consume); err != nil {
			return err
		}
	}
	return errWaveformPacketLimit
}

func matroskaWaveformDecoder(track container.Track) (codec.Decoder, error) {
	switch track.Codec {
	case codec.AACLC, codec.HEAAC:
		config, err := aac.ParseASC(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		if config.Channels == 0 {
			config.Channels = track.Fmt.Channels
		}
		return aac.NewDecoder(config, track.Fmt)
	case codec.FLAC:
		info, err := flac.ParseStreamInfo(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		return flac.NewDecoder(info, track.Fmt)
	case codec.PCM:
		config, err := pcm.ParseConfig(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		return pcm.NewDecoder(config, track.Fmt)
	case codec.Opus:
		config, err := opus.ParseOpusHead(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		return opus.NewDecoder(config, track.Fmt)
	default:
		return nil, ErrWaveformFormat
	}
}

func addMatroskaPeaks(wave *fileWaveform, pcm *waxaudio.Buffer, mix []StereoSample, start, end int) {
	var floats [waxaudio.MaxChannels][]float32
	var integers [waxaudio.MaxChannels][]int32
	var divisor float32
	if pcm.Fmt.Type == waxaudio.Float {
		for channel := range mix {
			floats[channel] = pcm.ChanF(channel)
		}
	} else {
		divisor = float32(uint32(1) << (pcm.Fmt.BitDepth - 1))
		for channel := range mix {
			integers[channel] = pcm.ChanI(channel)
		}
	}
	for frame := start; frame < end; frame++ {
		var sample StereoSample
		for channel, weight := range mix {
			var value float32
			if floats[channel] != nil {
				value = floats[channel][frame]
			} else {
				value = float32(integers[channel][frame]) / divisor
			}
			sample.Left += value * weight.Left
			sample.Right += value * weight.Right
		}
		wave.add(waveformStereoMagnitude(sample))
	}
}
