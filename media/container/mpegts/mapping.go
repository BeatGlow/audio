package mpegts

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// Codec IDs of the streams the container holds.
const (
	CodecAAC  media.CodecID = "aac"
	CodecMP3  media.CodecID = "mp3"
	CodecAC3  media.CodecID = "ac3"
	CodecEAC3 media.CodecID = "eac3"
)

// Native stream IDs. The headers of a native stream are the first frame's
// header, or for LATM the AudioSpecificConfig, then the first access units
// for the codecs that look at them, which is AAC.
const (
	nativeADTS = "adts"
	nativeLATM = "latm"
	nativeMPEG = "mpeg-audio"
	nativeAC3  = "ac3"
	nativeEAC3 = "eac3"
)

// mapping connects one codec to the container. There is no muxer, so
// Describe always fails.
type mapping struct{ codec media.CodecID }

func (mapping) Container() string      { return Name }
func (m mapping) Codec() media.CodecID { return m.codec }

func (m mapping) Describe(media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{}, nil, errorf("%w: no muxer", media.ErrUnsupported)
}

// Identify builds the stream from the first frame.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	switch {
	case m.codec == CodecAAC && n.ID == nativeADTS:
		return identifyADTS(n)
	case m.codec == CodecAAC && n.ID == nativeLATM:
		return identifyAAC(n, n.Headers[0])
	case m.codec == CodecMP3 && n.ID == nativeMPEG:
		return identifyMP3(n)
	case m.codec == CodecAC3 && n.ID == nativeAC3, m.codec == CodecEAC3 && n.ID == nativeEAC3:
		return identifyDolby(n, m.codec == CodecEAC3)
	}
	return media.Stream{}, media.NoMatch
}

// identifyADTS builds the AAC-LC AudioSpecificConfig of an ADTS header, as
// the adts container does.
func identifyADTS(n media.NativeStream) (media.Stream, media.Match) {
	h, err := mpeg4audio.ParseADTS(n.Headers[0])
	if err != nil || h.Profile != 1 || h.ChannelConfiguration < 1 {
		return media.Stream{}, media.NoMatch
	}
	return identifyAAC(n, mpeg4audio.LCConfig(h.SamplingFrequencyIndex, h.ChannelConfiguration))
}

// channelsOf is the channel count of a channel configuration of
// ISO/IEC 14496-3 table 1.19, up to 7.1.
var channelsOf = [...]int{0, 1, 2, 3, 4, 5, 6, 8}

// identifyAAC describes a stream from its AudioSpecificConfig. When the
// configuration leaves SBR unspecified, the first access units, headers after
// the first, can reveal an in-band SBR extension, as for the Matroska reader.
func identifyAAC(n media.NativeStream, asc []byte) (media.Stream, media.Match) {
	cfg, err := mpeg4audio.ParseASC(asc)
	if err != nil || cfg.SamplingFrequency == 0 || cfg.ChannelConfiguration >= len(channelsOf) {
		return media.Stream{}, media.NoMatch
	}
	if cfg.SBR < 0 && len(n.Headers) > 1 {
		if resolved, err := heaac.ResolveSBR(cfg, n.Headers[1:]); err == nil && resolved != nil {
			asc = resolved
		}
	}
	channels := channelsOf[cfg.ChannelConfiguration]
	if channels == 0 {
		channels = max(cfg.ProgramChannels, 1)
	}
	enc := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	if channels > 2 {
		enc = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	}
	return media.Stream{
		Codec:    CodecAAC,
		NativeID: n.ID,
		Config:   append([]byte(nil), asc...),
		Format:   audio.Format{RateHz: cfg.SamplingFrequency, Layout: audio.LayoutFromMask(channels, 0), Encoding: enc},
		TimeBase: cfg.SamplingFrequency,
		Frames:   media.NoTime,
	}, media.Matched
}

func identifyMP3(n media.NativeStream) (media.Stream, media.Match) {
	info, _, err := mp3.Parse(n.Headers[0], 0)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecMP3,
		NativeID: n.ID,
		Format: audio.Format{
			RateHz:   info.SampleRate,
			Layout:   audio.LayoutFromMask(info.Channels, 0),
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		},
		TimeBase: info.SampleRate,
		Frames:   media.NoTime,
	}, media.Matched
}

func identifyDolby(n media.NativeStream, enhanced bool) (media.Stream, media.Match) {
	d, err := dolby.NewDecoder(n.Headers[0], enhanced)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	format := d.PCMFormat()
	codec := CodecAC3
	if enhanced {
		codec = CodecEAC3
	}
	return media.Stream{
		Codec:    codec,
		NativeID: n.ID,
		Format:   format,
		TimeBase: format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}
