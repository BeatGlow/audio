package latm

import (
	"bytes"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

const nativeID = "latm-aac"

// mapping connects LOAS to the aac codec. The native stream's first header is
// the AudioSpecificConfig.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecAAC }

// Identify builds the stream from the AudioSpecificConfig. The format is the
// decoder's own.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativeID || len(n.Headers) == 0 || len(n.Headers[0]) == 0 {
		return media.Stream{}, media.NoMatch
	}
	asc := bytes.Clone(n.Headers[0])
	cfg, err := mpeg4audio.ParseASC(asc)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	format, err := aacFormat(cfg)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecAAC,
		NativeID: n.ID,
		Config:   asc,
		Format:   format,
		TimeBase: cfg.SamplingFrequency,
		Frames:   media.NoTime,
	}, media.Matched
}

// aacFormat is the format the decoder produces for a configuration.
func aacFormat(cfg *mpeg4audio.ASC) (audio.Format, error) {
	if cfg.SBR == 1 {
		if cfg.AllowsImplicitPS() {
			cp := *cfg
			cp.PS = 1
			cfg = &cp
		}
		d, err := heaac.NewDecoder(cfg)
		if err != nil {
			return audio.Format{}, err
		}
		return d.PCMFormat(), nil
	}
	core, err := heaac.NewCoreDecoder(cfg)
	if err != nil {
		return audio.Format{}, err
	}
	f := core.PCMFormat()
	if len(f.Layout) <= 2 {
		f.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	}
	return f, nil
}

// Describe reports that LOAS cannot be written.
func (mapping) Describe(media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{}, nil, errorf("%w: writing", media.ErrUnsupported)
}
