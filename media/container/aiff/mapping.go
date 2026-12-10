package aiff

import (
	"fmt"

	ima4adpcm "github.com/BeatGlow/audio/internal/aiff"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// maxChannels bounds the channel count, as in the legacy readers and writers.
const maxChannels = 32

// Compression codes, as stored in the COMM chunk of AIFF-C.
const (
	codeNone  = "NONE"
	codeTwos  = "twos"
	codeSowt  = "sowt"
	codeFloat = "fl32"
	codeDbl   = "fl64"
	codeALaw  = "alaw"
	codeULaw  = "ulaw"
	codeIMA4  = "ima4"
)

// mapping connects one codec ID to the compression codes of one profile.
type mapping struct {
	container string
	codec     media.CodecID
}

func (m mapping) Container() string { return m.container }
func (m mapping) Codec() media.CodecID {
	return m.codec
}

// Identify turns a COMM description into a stream. The native ID is the
// compression code, or NONE for plain AIFF, and the format carries the
// sample size from COMM in Encoding.Bits.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	id, enc, ok := identify(n.ID, n.Format.Encoding.Bits)
	if !ok || id != m.codec {
		return media.Stream{}, media.NoMatch
	}
	f := n.Format.Clone()
	f.Encoding = enc
	return media.Stream{
		Codec:    id,
		NativeID: n.ID,
		Format:   f,
		TimeBase: f.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the compression code and the stored plane order. The CHAN
// chunk lists channels in layout order, so the planes are stored in layout
// order too.
func (m mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	p := profileNamed(m.container)
	if p == nil {
		return media.NativeStream{}, nil, fmt.Errorf("aiff: %w: container %q", media.ErrUnsupported, m.container)
	}
	if s.Codec != m.codec {
		return media.NativeStream{}, nil, fmt.Errorf("aiff: %w: mapping for %s given codec %q", media.ErrUnsupported, m.codec, s.Codec)
	}
	return p.describe(s)
}

func profileNamed(name string) *Profile {
	switch name {
	case Name:
		return aiffProfile
	case NameAIFC:
		return AIFC
	case NameAIFCTwos:
		return AIFCTwos
	}
	return nil
}

// width returns the stored bytes per sample for 1 to 32 valid bits.
func width(bits int) int { return (bits + 7) / 8 }

func intCodec(bits int, little bool) media.CodecID {
	switch width(bits) {
	case 1:
		return pcmS8BE
	case 2:
		if little {
			return pcmS16LE
		}
		return pcmS16BE
	case 3:
		if little {
			return pcmS24LE
		}
		return pcmS24BE
	}
	if little {
		return pcmS32LE
	}
	return pcmS32BE
}

// identify mirrors the legacy ParseSampleFormat.
func identify(compression string, bits int) (media.CodecID, audio.Encoding, bool) {
	signed := func(little bool) (media.CodecID, audio.Encoding, bool) {
		if bits < 1 || bits > 32 {
			return "", audio.Encoding{}, false
		}
		return intCodec(bits, little), audio.Encoding{Kind: audio.SignedPCM, Bits: bits}, true
	}
	s16 := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	switch compression {
	case "", codeNone, codeTwos:
		return signed(false)
	case codeSowt:
		return signed(true)
	case codeFloat, "FL32":
		return pcmF32BE, audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, true
	case codeDbl, "FL64":
		return pcmF64BE, audio.Encoding{Kind: audio.FloatPCM, Bits: 64}, true
	case codeALaw, "ALAW":
		return alaw, s16, true
	case codeULaw, "ULAW":
		return mulaw, s16, true
	case codeIMA4:
		return ima4, s16, true
	}
	return "", audio.Encoding{}, false
}

// describe checks a stream against the profile and names its compression.
func (p *Profile) describe(s media.Stream) (media.NativeStream, []int, error) {
	fail := func(format string, args ...any) (media.NativeStream, []int, error) {
		return media.NativeStream{}, nil, fmt.Errorf("aiff: "+format, args...)
	}
	if !p.Accepts(s.Codec) {
		return fail("%w: %s cannot hold codec %q", media.ErrUnsupported, p.name, s.Codec)
	}
	f := s.Format
	channels := len(f.Layout)
	if channels < 1 || channels > maxChannels || f.RateHz <= 0 || f.RateHz > maxSampleRate {
		return fail("%w: channel count or sample rate out of range", audio.ErrFormat)
	}
	if _, err := ima4adpcm.EncodeLayout(f.Layout); err != nil {
		return media.NativeStream{}, nil, err
	}
	enc := f.Encoding
	need := func(kind audio.Kind, bits int) error {
		if enc.Kind != kind || enc.Bits != bits {
			return fmt.Errorf("aiff: %w: %s requires %v %d-bit input, got %v %d-bit",
				audio.ErrFormat, s.Codec, kind, bits, enc.Kind, enc.Bits)
		}
		return nil
	}
	var code string
	var err error
	switch s.Codec {
	case pcmS8BE, pcmS16BE, pcmS24BE, pcmS32BE:
		code = codeNone
		switch {
		case enc.Kind != audio.SignedPCM || enc.Bits < 1 || enc.Bits > 32:
			err = fmt.Errorf("aiff: %w: AIFF integer PCM needs signed 1- to 32-bit input", audio.ErrFormat)
		case intCodec(enc.Bits, false) != s.Codec:
			err = fmt.Errorf("aiff: %w: %s cannot hold %d-bit samples", audio.ErrFormat, s.Codec, enc.Bits)
		case p.twos:
			code, err = codeTwos, need(audio.SignedPCM, 16)
		}
	case pcmS16LE:
		code, err = codeSowt, need(audio.SignedPCM, 16)
	case pcmF32BE:
		code, err = codeFloat, need(audio.FloatPCM, 32)
	case pcmF64BE:
		code, err = codeDbl, need(audio.FloatPCM, 64)
	case alaw:
		code, err = codeALaw, need(audio.SignedPCM, 16)
	case mulaw:
		code, err = codeULaw, need(audio.SignedPCM, 16)
	case ima4:
		code, err = codeIMA4, need(audio.SignedPCM, 16)
	}
	if err != nil {
		return media.NativeStream{}, nil, err
	}
	planes := make([]int, channels)
	for i := range planes {
		planes[i] = i
	}
	return media.NativeStream{ID: code, Format: f.Clone()}, planes, nil
}
