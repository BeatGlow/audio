package caf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/media"
)

// Format IDs of the desc chunk, and its flags for linear PCM.
const (
	idLPCM = "lpcm"
	idALAC = "alac"
	idALaw = "alaw"
	idULaw = "ulaw"
	idIMA4 = "ima4"

	flagFloat        = 1 << 0 // kCAFLinearPCMFormatFlagIsFloat
	flagLittleEndian = 1 << 1 // kCAFLinearPCMFormatFlagIsLittleEndian

	descSize = 32
	// maxChannels bounds the channel count, as in the other containers.
	maxChannels = 32
	// ima4 packs 64 frames into 34 bytes per channel.
	ima4Frames = 64
	ima4Bytes  = 34
)

// desc is the audio description chunk.
type desc struct {
	rate            float64
	format          string
	flags           uint32
	bytesPerPacket  uint32
	framesPerPacket uint32
	channels        uint32
	bits            uint32
}

func parseDesc(b []byte) (desc, bool) {
	if len(b) < descSize {
		return desc{}, false
	}
	o := binary.BigEndian
	d := desc{
		rate:            math.Float64frombits(o.Uint64(b)),
		format:          string(b[8:12]),
		flags:           o.Uint32(b[12:]),
		bytesPerPacket:  o.Uint32(b[16:]),
		framesPerPacket: o.Uint32(b[20:]),
		channels:        o.Uint32(b[24:]),
		bits:            o.Uint32(b[28:]),
	}
	return d, d.rate >= 1 && d.rate <= math.MaxInt32 && d.channels >= 1 && d.channels <= maxChannels
}

func (d desc) marshal() []byte {
	b := make([]byte, descSize)
	o := binary.BigEndian
	o.PutUint64(b, math.Float64bits(d.rate))
	copy(b[8:], d.format)
	o.PutUint32(b[12:], d.flags)
	o.PutUint32(b[16:], d.bytesPerPacket)
	o.PutUint32(b[20:], d.framesPerPacket)
	o.PutUint32(b[24:], d.channels)
	o.PutUint32(b[28:], d.bits)
	return b
}

// mapping connects one codec ID to the desc chunk and magic cookie.
type mapping struct{ codec media.CodecID }

func (m mapping) Container() string    { return Name }
func (m mapping) Codec() media.CodecID { return m.codec }

// Identify reads Headers[0] as the desc chunk body and Headers[1], when
// present, as the magic cookie. Format.Layout is the layout of the chan
// chunk, when the file has one.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	d, ok := parseDesc(n.Headers[0])
	if !ok {
		return media.Stream{}, media.NoMatch
	}
	var cookie []byte
	if len(n.Headers) > 1 {
		cookie = n.Headers[1]
	}
	id, enc, config, ok := identify(d, cookie)
	if !ok || id != m.codec {
		return media.Stream{}, media.NoMatch
	}
	channels := int(d.channels)
	layout := slices.Clone(n.Format.Layout)
	if id == alac {
		layout = core.PCMLayout(channels)
	} else if len(layout) != channels {
		layout = defaultLayout(channels)
	}
	rate := int(math.Round(d.rate))
	return media.Stream{
		Codec:    id,
		NativeID: d.format,
		Config:   config,
		Format:   audio.Format{RateHz: rate, Layout: layout, Encoding: enc},
		TimeBase: rate,
		Frames:   media.NoTime,
	}, media.Matched
}

// defaultLayout is the layout of a file without a usable chan chunk.
func defaultLayout(channels int) audio.Layout {
	return audio.LayoutFromMask(channels, 0)
}

// identify names the codec of a desc, with the sample encoding and the
// codec configuration.
func identify(d desc, cookie []byte) (id media.CodecID, enc audio.Encoding, config []byte, ok bool) {
	channels := d.channels
	s16 := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	switch d.format {
	case idLPCM:
		if d.framesPerPacket != 1 || d.bytesPerPacket == 0 || d.bytesPerPacket%channels != 0 {
			return
		}
		width := d.bytesPerPacket / channels
		little := d.flags&flagLittleEndian != 0
		if d.flags&flagFloat != 0 {
			switch {
			case width == 4 && little:
				return pcmF32LE, audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, nil, true
			case width == 4:
				return pcmF32BE, audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, nil, true
			case width == 8 && little:
				return pcmF64LE, audio.Encoding{Kind: audio.FloatPCM, Bits: 64}, nil, true
			case width == 8:
				return pcmF64BE, audio.Encoding{Kind: audio.FloatPCM, Bits: 64}, nil, true
			}
			return
		}
		bits := int(d.bits)
		if bits < 1 || bits > int(width)*8 {
			bits = int(width) * 8
		}
		enc = audio.Encoding{Kind: audio.SignedPCM, Bits: bits}
		switch {
		case width == 1:
			return pcmS8, enc, nil, true
		case width == 2 && little:
			return pcmS16LE, enc, nil, true
		case width == 2:
			return pcmS16BE, enc, nil, true
		case width == 3 && little:
			return pcmS24LE, enc, nil, true
		case width == 3:
			return pcmS24BE, enc, nil, true
		case width == 4 && little:
			return pcmS32LE, enc, nil, true
		case width == 4:
			return pcmS32BE, enc, nil, true
		}
	case idALAC:
		config = alacConfig(cookie)
		if config == nil {
			return
		}
		cfg, err := core.ParseMagicCookie(config)
		if err != nil || cfg.NumChannels != uint8(channels) || channels > 8 || !core.ValidDepth(int(cfg.BitDepth)) {
			return
		}
		return alac, audio.Encoding{Kind: audio.SignedPCM, Bits: int(cfg.BitDepth)}, config, true
	case idALaw:
		return alaw, s16, nil, d.bytesPerPacket == channels && d.framesPerPacket == 1
	case idULaw:
		return mulaw, s16, nil, d.bytesPerPacket == channels && d.framesPerPacket == 1
	case idIMA4:
		return ima4, s16, nil, d.bytesPerPacket == channels*ima4Bytes && d.framesPerPacket == ima4Frames
	}
	return
}

// alacConfig extracts the 24-byte ALACSpecificConfig from a magic cookie.
// Apple's tools write it bare, and QuickTime style cookies wrap it in a frma
// atom and an alac atom. Later atoms, such as the channel layout, are
// dropped.
func alacConfig(cookie []byte) []byte {
	const atomHeader = 12
	data := cookie
	if len(data) >= atomHeader && string(data[4:8]) == "frma" {
		data = data[atomHeader:]
	}
	if len(data) >= atomHeader && string(data[4:8]) == "alac" {
		data = data[atomHeader:]
	}
	if len(data) < core.ConfigSize {
		return nil
	}
	return bytes.Clone(data[:core.ConfigSize])
}

// Describe gives the desc chunk body as Headers[0] and, for ALAC, the magic
// cookie as Headers[1]. Planes are stored in layout order.
func (m mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != m.codec {
		return media.NativeStream{}, nil, fmt.Errorf("caf: %w: mapping for %s given codec %q", media.ErrUnsupported, m.codec, s.Codec)
	}
	d, err := describe(s)
	if err != nil {
		return media.NativeStream{}, nil, err
	}
	headers := [][]byte{d.marshal()}
	if s.Codec == alac {
		headers = append(headers, cookie(s))
	}
	return media.NativeStream{ID: d.format, Headers: headers, Format: s.Format.Clone()}, nil, nil
}

// describe builds the desc chunk of a stream.
func describe(s media.Stream) (desc, error) {
	f := s.Format
	channels := len(f.Layout)
	if channels < 1 || channels > maxChannels || f.RateHz < 1 || f.RateHz > math.MaxInt32 {
		return desc{}, fmt.Errorf("caf: %w: channel count or sample rate out of range", audio.ErrFormat)
	}
	d := desc{rate: float64(f.RateHz), channels: uint32(channels)}
	enc := f.Encoding
	need := func(kind audio.Kind, bits int) error {
		if enc.Kind != kind || enc.Bits != bits {
			return fmt.Errorf("caf: %w: %s requires %v %d-bit input, got %v %d-bit",
				audio.ErrFormat, s.Codec, kind, bits, enc.Kind, enc.Bits)
		}
		return nil
	}
	pcm := func(width int, float, little bool) error {
		d.format = idLPCM
		d.framesPerPacket = 1
		d.bytesPerPacket = uint32(channels * width)
		if little {
			d.flags |= flagLittleEndian
		}
		if float {
			d.flags |= flagFloat
			d.bits = uint32(width * 8)
			return need(audio.FloatPCM, width*8)
		}
		if enc.Kind != audio.SignedPCM || enc.Bits < 1 || enc.Bits > width*8 {
			return fmt.Errorf("caf: %w: %s cannot hold %v %d-bit samples", audio.ErrFormat, s.Codec, enc.Kind, enc.Bits)
		}
		d.bits = uint32(enc.Bits)
		return nil
	}
	var err error
	switch s.Codec {
	case pcmS8:
		err = pcm(1, false, false)
	case pcmS16LE, pcmS16BE:
		err = pcm(2, false, s.Codec == pcmS16LE)
	case pcmS24LE, pcmS24BE:
		err = pcm(3, false, s.Codec == pcmS24LE)
	case pcmS32LE, pcmS32BE:
		err = pcm(4, false, s.Codec == pcmS32LE)
	case pcmF32LE, pcmF32BE:
		err = pcm(4, true, s.Codec == pcmF32LE)
	case pcmF64LE, pcmF64BE:
		err = pcm(8, true, s.Codec == pcmF64LE)
	case alaw, mulaw:
		d.format, d.bytesPerPacket, d.framesPerPacket, d.bits = idALaw, uint32(channels), 1, 8
		if s.Codec == mulaw {
			d.format = idULaw
		}
		err = need(audio.SignedPCM, 16)
	case ima4:
		d.format, d.bytesPerPacket, d.framesPerPacket = idIMA4, uint32(channels*ima4Bytes), ima4Frames
		err = need(audio.SignedPCM, 16)
	case alac:
		if channels > 8 || !core.ValidDepth(enc.Bits) || enc.Kind != audio.SignedPCM {
			return desc{}, fmt.Errorf("caf: %w: ALAC takes 16-, 20-, 24- or 32-bit signed PCM in up to eight channels", audio.ErrFormat)
		}
		cfg, cerr := core.ParseMagicCookie(s.Config)
		if cerr != nil || len(s.Config) != core.ConfigSize || int(cfg.NumChannels) != channels {
			return desc{}, fmt.Errorf("caf: %w: ALAC stream without a valid 24-byte configuration", media.ErrUnsupported)
		}
		d.format, d.framesPerPacket = idALAC, core.FramesPerPacket
		// The flags hold the source bit depth code of Apple's tools.
		d.flags = map[int]uint32{16: 1, 20: 2, 24: 3, 32: 4}[enc.Bits]
	default:
		return desc{}, fmt.Errorf("caf: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return d, err
}

// cookie builds the magic cookie of an ALAC stream the way Apple's tools do:
// the bare configuration, followed by the codec's own channel layout atom
// for more than two channels.
func cookie(s media.Stream) []byte {
	c := bytes.Clone(s.Config)
	if channels := len(s.Format.Layout); channels > 2 {
		atom := make([]byte, 24)
		binary.BigEndian.PutUint32(atom, uint32(len(atom)))
		copy(atom[4:], "chan")
		binary.BigEndian.PutUint32(atom[12:], core.ChannelLayoutTag(channels))
		c = append(c, atom...)
	}
	return c
}
