package mp4

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/dts"
	flacheader "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/media"
)

// aacMapping connects mp4a to the aac codec. The native stream's first header
// is the AudioSpecificConfig. Any further headers are the first access units
// of the track, which the mapping uses to find SBR signalled only in the
// stream.
type aacMapping struct{}

func (aacMapping) Container() string    { return Name }
func (aacMapping) Codec() media.CodecID { return CodecAAC }

// Identify builds the stream from the AudioSpecificConfig. The format is the
// decoder's own.
func (aacMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != NativeAAC || len(n.Headers) == 0 || len(n.Headers[0]) == 0 {
		return media.Stream{}, media.NoMatch
	}
	asc := bytes.Clone(n.Headers[0])
	cfg, err := mpeg4audio.ParseASC(asc)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	if cfg.SBR < 0 && len(n.Headers) > 1 {
		resolved, err := heaac.ResolveSBR(cfg, n.Headers[1:])
		if err != nil {
			return media.Stream{}, media.NoMatch
		}
		if resolved != nil {
			asc = resolved
			if cfg, err = mpeg4audio.ParseASC(asc); err != nil {
				return media.Stream{}, media.NoMatch
			}
		}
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

// Describe gives the AudioSpecificConfig as the stream's header.
func (aacMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecAAC || len(s.Config) == 0 {
		return media.NativeStream{}, nil, fmt.Errorf("mp4: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{
		ID:      NativeAAC,
		Headers: [][]byte{bytes.Clone(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}

// alacMapping connects the alac sample entry to the alac codec. The native
// stream's header is the ALACSpecificConfig.
type alacMapping struct{}

func (alacMapping) Container() string    { return Name }
func (alacMapping) Codec() media.CodecID { return CodecALAC }

func (alacMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != NativeALAC || len(n.Headers) == 0 || len(n.Headers[0]) != alac.ConfigSize {
		return media.Stream{}, media.NoMatch
	}
	cfg, err := alac.ParseMagicCookie(n.Headers[0])
	if err != nil || cfg.SampleRate == 0 || cfg.NumChannels == 0 || cfg.NumChannels > 8 {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecALAC,
		NativeID: n.ID,
		Config:   bytes.Clone(n.Headers[0]),
		Format: audio.Format{
			RateHz:   int(cfg.SampleRate),
			Layout:   alac.PCMLayout(int(cfg.NumChannels)),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: int(cfg.BitDepth)},
		},
		TimeBase: int(cfg.SampleRate),
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the ALACSpecificConfig as the stream's header. The stored
// planes are in the order of the layout.
func (alacMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecALAC || len(s.Config) != alac.ConfigSize {
		return media.NativeStream{}, nil, fmt.Errorf("mp4: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{
		ID:      NativeALAC,
		Headers: [][]byte{bytes.Clone(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}

// opusMapping connects the Opus sample entry to the opus codec. The native
// stream's header is the body of the dOps box, which the mapping translates
// to the OpusHead of RFC 7845 section 5.
type opusMapping struct{}

func (opusMapping) Container() string    { return Name }
func (opusMapping) Codec() media.CodecID { return CodecOpus }

// opusRate is the rate of every Opus stream, and the unit of the pre-skip.
const opusRate = 48000

func (opusMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != NativeOpus || len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	head, err := box.ParseDOps(n.Headers[0])
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	d, err := opus.NewDecoder(head)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecOpus,
		NativeID: n.ID,
		Config:   head,
		Format:   d.PCMFormat(),
		TimeBase: opusRate,
		PreSkip:  d.PreSkip(),
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe is not supported: the container does not write Opus.
func (opusMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{}, nil, fmt.Errorf("mp4: %w: writing codec %q", media.ErrUnsupported, s.Codec)
}

// flacMapping connects the fLaC sample entry to the flac codec, as the FLAC
// in ISO base media mapping of Xiph defines it. The native stream's header is
// the body of the dfLa box: a full box header, then FLAC metadata blocks that
// start with STREAMINFO. Stream.Config is the 34-byte STREAMINFO body.
type flacMapping struct{}

func (flacMapping) Container() string    { return Name }
func (flacMapping) Codec() media.CodecID { return CodecFLAC }

// dfLaStreamInfo returns the STREAMINFO body of a dfLa box body.
func dfLaStreamInfo(dfLa []byte) ([]byte, bool) {
	// Version 0 and no flags, then a metadata block header of the last-block
	// flag, the block type and a 24-bit length.
	if len(dfLa) < 4+4+flacheader.StreamInfoSize || dfLa[0] != 0 {
		return nil, false
	}
	block := dfLa[4:]
	if block[0]&0x7f != 0 || int(block[1])<<16|int(block[2])<<8|int(block[3]) != flacheader.StreamInfoSize {
		return nil, false
	}
	return block[4 : 4+flacheader.StreamInfoSize], true
}

// dfLaBody builds the body of a dfLa box holding only STREAMINFO.
func dfLaBody(info []byte) []byte {
	body := []byte{0, 0, 0, 0, 0x80, 0, 0, flacheader.StreamInfoSize}
	return append(body, info...)
}

func (flacMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != NativeFLAC || len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	body, ok := dfLaStreamInfo(n.Headers[0])
	if !ok {
		return media.Stream{}, media.NoMatch
	}
	info, err := flacheader.ParseStreamInfo(body)
	if err != nil || info.SampleRate == 0 || info.BitDepth < 4 || info.Channels < 1 || info.Channels > 8 {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecFLAC,
		NativeID: n.ID,
		Config:   bytes.Clone(body),
		Format: audio.Format{
			RateHz:   info.SampleRate,
			Layout:   audio.LayoutFromMask(info.Channels, 0),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: info.BitDepth},
		},
		TimeBase: info.SampleRate,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the dfLa body as the stream's header. The codec orders the
// channels of its packets, so the stored plane order is the layout order.
func (flacMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if err := checkFLAC(s); err != nil {
		return media.NativeStream{}, nil, err
	}
	return media.NativeStream{
		ID:      NativeFLAC,
		Headers: [][]byte{dfLaBody(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}

// checkFLAC checks that a stream is a FLAC stream the container can write.
func checkFLAC(s media.Stream) error {
	if s.Codec != CodecFLAC {
		return fmt.Errorf("mp4: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	info, err := flacheader.ParseStreamInfo(s.Config)
	if err != nil {
		return fmt.Errorf("mp4: %w: %w", audio.ErrFormat, err)
	}
	f := s.Format
	switch {
	case f.Encoding.Kind != audio.SignedPCM || f.Encoding.Bits != info.BitDepth || info.BitDepth < 8 || info.BitDepth > 32,
		len(f.Layout) != info.Channels || f.RateHz != info.SampleRate:
		return fmt.Errorf("mp4: %w: STREAMINFO disagrees with the stream format", audio.ErrFormat)
	case info.Channels > 8 || !slices.Equal(f.Layout, audio.LayoutFromMask(info.Channels, 0)):
		return fmt.Errorf("mp4: %w: the channel layout is not a default FLAC layout", media.ErrUnsupported)
	}
	return nil
}

// dtsMapping connects the sample entries of DTS to the dts codec. The native
// stream's first header is the body of the ddts box of ETSI TS 102 114
// annex E, which can be empty, and the second is the first access unit, which
// tells the decoder's format.
type dtsMapping struct{}

func (dtsMapping) Container() string    { return Name }
func (dtsMapping) Codec() media.CodecID { return CodecDTS }

func (dtsMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if !isDTSEntry(n.ID) {
		return media.Stream{}, media.NoMatch
	}
	if len(n.Headers) < 2 {
		return media.Stream{}, media.NeedMore
	}
	d, err := dts.NewDecoder(n.Headers[1])
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	f := d.PCMFormat()
	return media.Stream{
		Codec:    CodecDTS,
		NativeID: n.ID,
		Format:   f,
		TimeBase: f.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe is not supported: the container does not write DTS.
func (dtsMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{}, nil, fmt.Errorf("mp4: %w: writing codec %q", media.ErrUnsupported, s.Codec)
}

// isDTSEntry reports whether a native ID is a DTS sample entry: dtsc for
// the Core, dtsh for Core with extension substreams, dtsl for the lossless
// extension and dtse for DTS Express.
func isDTSEntry(id string) bool {
	switch id {
	case NativeDTSC, NativeDTSH, NativeDTSL, NativeDTSE:
		return true
	}
	return false
}

// dtsEntry names the DTS entry of a track, from its sample entry type or, for
// an mp4a entry, the DTS object types of its esds box (ISO/IEC 14496-1
// table 5), which is how ffmpeg writes DTS. It returns "" for other tracks.
func dtsEntry(codec string, objectType byte) string {
	if isDTSEntry(codec) {
		return codec
	}
	if codec == NativeAAC {
		switch objectType {
		case 0xa9:
			return NativeDTSC
		case 0xaa:
			return NativeDTSH
		case 0xab:
			return NativeDTSL
		case 0xac:
			return NativeDTSE
		}
	}
	return ""
}

// packetTicks gives the length of every access unit, in ticks of a media
// timescale, for the codecs that decode a fixed number of samples from each.
// The decoded position of a packet is then its index times this length, even
// when the sample table of an odd file disagrees. It returns 0 when the codec
// has no fixed length, or the timescale is no multiple of the codec's rate.
// A timescale of 0 stands for the codec's own rate.
func packetTicks(s media.Stream, timescale int64) int64 {
	switch s.Codec {
	case CodecAAC:
		cfg, err := mpeg4audio.ParseASC(s.Config)
		if err != nil || cfg.FrameLengthFlag {
			return 0
		}
		core := int64(cfg.SamplingFrequency)
		if timescale == 0 {
			timescale = core
		}
		if core == 0 || timescale%core != 0 {
			return 0
		}
		return 1024 * timescale / core
	case CodecALAC:
		cfg, err := alac.ParseMagicCookie(s.Config)
		if err != nil || cfg.FrameLength == 0 || cfg.SampleRate == 0 {
			return 0
		}
		if timescale != 0 && timescale != int64(cfg.SampleRate) {
			return 0
		}
		return int64(cfg.FrameLength)
	}
	return 0
}
