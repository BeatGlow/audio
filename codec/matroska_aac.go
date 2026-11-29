package codec

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/heaac"
)

type matroskaAACDecoder struct {
	decoder *heaac.Decoder
	format  audio.Format
	order   [6]int
	plane   [6][]float32
	err     error
}

func newMatroskaAACDecoder(track matroskaPacketTrack) (packetPCMDecoder, error) {
	config, err := heaac.ParseASC(track.codecPrivate)
	if err != nil {
		return nil, matroskaAACError(err)
	}
	if config.SBR != 1 && config.ChannelConfiguration == aac51Config && !config.FrameLengthFlag {
		decoder, err := aaclc.NewDecoder(config.SamplingFrequency)
		if err != nil {
			return nil, matroskaAACError(err)
		}
		return decoder, nil
	}
	// When the ASC leaves PS unspecified, Matroska's channel count declares
	// the presentation width. The PS tool may first appear after the lead-in.
	if config.AllowsImplicitPS() && track.channels == 2 {
		config.PS = 1
	}
	decoder, err := heaac.NewDecoder(config)
	if err != nil {
		return nil, matroskaAACError(err)
	}
	channels := decoder.OutputChannels()
	d := &matroskaAACDecoder{decoder: decoder}
	d.format.RateHz = decoder.OutputSampleRate()
	d.format.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	switch channels {
	case 1:
		d.format.Layout = audio.Layout{audio.Mono}
	case 2:
		d.format.Layout = audio.Layout{audio.FrontLeft, audio.FrontRight}
		d.order[1] = 1
	default:
		names := decoder.ChannelNames()
		// AAC's bitstream order puts the centre first and LFE last.
		// Use the same plane order as the existing native AAC-LC decoder.
		for _, speaker := range []audio.Channel{
			audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.LFE,
			audio.BackLeft, audio.BackRight, audio.BackCenter,
		} {
			for i, name := range names {
				if name == string(speaker) {
					d.order[len(d.format.Layout)] = i
					d.format.Layout = append(d.format.Layout, speaker)
				}
			}
		}
		if len(d.format.Layout) != channels {
			return nil, fmt.Errorf("%w: unknown HE-AAC channel layout", audio.ErrUnsupportedFormat)
		}
	}
	return d, nil
}

func matroskaAACError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}

func (d *matroskaAACDecoder) PCMFormat() audio.Format { return d.format.Clone() }

func (d *matroskaAACDecoder) Decode(packet []byte) (codecpcm.Block, error) {
	if d.err != nil {
		return codecpcm.Block{}, d.err
	}
	samples, err := d.decoder.DecodeAU(packet)
	if err != nil {
		d.err = matroskaAACError(err)
		return codecpcm.Block{}, d.err
	}
	channels := len(d.format.Layout)
	if len(samples)%channels != 0 {
		d.err = errors.New("AAC output does not match its channel layout")
		return codecpcm.Block{}, d.err
	}
	frames := len(samples) / channels
	for ch := range channels {
		if cap(d.plane[ch]) < frames {
			d.plane[ch] = make([]float32, frames)
		} else {
			d.plane[ch] = d.plane[ch][:frames]
		}
		for i := range frames {
			d.plane[ch][i] = samples[i*channels+d.order[ch]]
		}
	}
	return codecpcm.Block{Float32: d.plane[:channels]}, nil
}
