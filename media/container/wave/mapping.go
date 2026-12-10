package wave

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func errorf(format string, args ...any) error {
	return fmt.Errorf("wave: "+format, args...)
}

// spec ties a codec ID to its WAVE format tag and storage width.
type spec struct {
	id   media.CodecID
	tag  uint16
	bits int
	kind audio.Kind // Kind of the stream's PCM format.
}

func (s spec) compand() bool { return s.tag == aLawTag || s.tag == muLawTag }

var specs = []spec{
	{"pcm-u8", pcmTag, 8, audio.UnsignedPCM},
	{"pcm-s16le", pcmTag, 16, audio.SignedPCM},
	{"pcm-s24le", pcmTag, 24, audio.SignedPCM},
	{"pcm-s32le", pcmTag, 32, audio.SignedPCM},
	{"pcm-f32le", floatTag, 32, audio.FloatPCM},
	{"pcm-f64le", floatTag, 64, audio.FloatPCM},
	{"alaw", aLawTag, 8, audio.SignedPCM},
	{"mulaw", muLawTag, 8, audio.SignedPCM},
}

func specFor(id media.CodecID) (spec, bool) {
	for _, s := range specs {
		if s.id == id {
			return s, true
		}
	}
	return spec{}, false
}

// waveFormat is a decoded fmt chunk.
type waveFormat struct {
	tag      uint16 // The effective format tag, from the subformat when extensible.
	channels int
	rate     int
	bits     int // Storage bits per sample.
	valid    int
	mask     uint32
}

// parseFormat reads a WAVEFORMAT, WAVEFORMATEX or WAVEFORMATEXTENSIBLE body.
func parseFormat(body []byte) (waveFormat, bool) {
	if len(body) < baseFormatSize {
		return waveFormat{}, false
	}
	order := binary.LittleEndian
	f := waveFormat{
		tag:      order.Uint16(body),
		channels: int(order.Uint16(body[2:])),
		rate:     int(order.Uint32(body[4:])),
		bits:     int(order.Uint16(body[14:])),
	}
	f.valid = f.bits
	if f.tag == extensibleTag {
		if len(body) < extensibleFormatSize {
			return waveFormat{}, false
		}
		if v := int(order.Uint16(body[18:])); v > 0 {
			f.valid = v
		}
		f.mask = order.Uint32(body[20:])
		f.tag = order.Uint16(body[24:])
	}
	return f, f.channels > 0 && f.rate > 0
}

// appendFormat builds a fmt chunk body of size 16, 18 or 40.
func appendFormat(f waveFormat, size int) []byte {
	order := binary.LittleEndian
	frameBytes := f.channels * f.bits / 8
	body := make([]byte, extensibleFormatSize)
	order.PutUint16(body[0:], f.tag)
	order.PutUint16(body[2:], uint16(f.channels))
	order.PutUint32(body[4:], uint32(f.rate))
	order.PutUint32(body[8:], uint32(uint64(f.rate)*uint64(frameBytes)))
	order.PutUint16(body[12:], uint16(frameBytes))
	order.PutUint16(body[14:], uint16(f.bits))
	if size == extensibleFormatSize {
		order.PutUint16(body[0:], extensibleTag)
		order.PutUint16(body[16:], extensibleFormatSize-18)
		order.PutUint16(body[18:], uint16(f.valid))
		order.PutUint32(body[20:], f.mask)
		order.PutUint16(body[24:], f.tag)
		copy(body[26:], subformatGUIDSuffix)
	}
	return body[:size]
}

func nativeID(tag uint16) string { return fmt.Sprintf("0x%04x", tag) }

// mapping connects one WAVE format tag and width to a codec.
type mapping struct{ spec spec }

func (m mapping) Container() string    { return Name }
func (m mapping) Codec() media.CodecID { return m.spec.id }

// Identify reads the format from the first header, a fmt chunk body.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	f, ok := parseFormat(n.Headers[0])
	if !ok || f.tag != m.spec.tag || f.bits != m.spec.bits {
		return media.Stream{}, media.NoMatch
	}
	enc := audio.Encoding{Kind: m.spec.kind, Bits: f.valid}
	switch {
	case m.spec.compand():
		enc = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	case m.spec.kind == audio.FloatPCM:
		enc.Bits = f.bits
	}
	return media.Stream{
		Codec:    m.spec.id,
		NativeID: n.ID,
		Format: audio.Format{
			RateHz:   f.rate,
			Layout:   audio.LayoutFromMask(f.channels, f.mask),
			Encoding: enc,
		},
		TimeBase: f.rate,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe builds the smallest fmt chunk that holds the stream and gives the
// plane order WAVE stores: speakers in increasing speaker-mask bit order.
func (m mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	sp := m.spec
	if s.Codec != sp.id {
		return media.NativeStream{}, nil, errorf("%w: mapping %s cannot describe codec %q", media.ErrUnsupported, sp.id, s.Codec)
	}
	pcm := s.Format
	channels := len(pcm.Layout)
	if channels == 0 || channels > maxChannels || pcm.RateHz <= 0 || pcm.RateHz > math.MaxInt32 {
		return media.NativeStream{}, nil, errorf("%w: channel count or rate out of range", audio.ErrFormat)
	}
	valid := sp.bits
	if !sp.compand() {
		valid = pcm.Encoding.Bits
		okKind := pcm.Encoding.Kind == sp.kind
		if sp.kind == audio.FloatPCM && valid != sp.bits || valid < 1 || valid > sp.bits || !okKind {
			return media.NativeStream{}, nil, errorf("%w: codec %s cannot hold %+v", audio.ErrFormat, sp.id, pcm.Encoding)
		}
	}
	mask, planes, err := channelOrder(pcm.Layout)
	if err != nil {
		return media.NativeStream{}, nil, err
	}
	if uint64(pcm.RateHz)*uint64(channels*sp.bits/8) > math.MaxUint32 {
		return media.NativeStream{}, nil, errorf("%w: byte rate out of range", audio.ErrFormat)
	}
	f := waveFormat{tag: sp.tag, channels: channels, rate: pcm.RateHz, bits: sp.bits, valid: valid, mask: mask}
	size := baseFormatSize
	implicit := slices.Equal(pcm.Layout, audio.MonoLayout) || slices.Equal(pcm.Layout, audio.StereoLayout)
	switch {
	case !implicit || valid != sp.bits:
		size = extensibleFormatSize
	case sp.tag != pcmTag:
		size = 18 // WAVEFORMATEX includes a zero cbSize.
	}
	return media.NativeStream{
		ID:      nativeID(sp.tag),
		Headers: [][]byte{appendFormat(f, size)},
		Format:  pcm.Clone(),
	}, planes, nil
}

// channelOrder returns the WAVEFORMATEXTENSIBLE mask and the stored order of
// the layout's planes, nil when the layout order is already the stored one.
// An unpositioned layout has a zero mask.
func channelOrder(layout audio.Layout) (uint32, []int, error) {
	if slices.Equal(layout, audio.MonoLayout) {
		return 0, nil, nil
	}
	speakers := audio.LayoutFromMask(18, 0x3ffff)
	order := make([]int, 0, len(layout))
	var mask uint32
	for i, speaker := range speakers {
		if index := slices.Index(layout, speaker); index >= 0 {
			mask |= 1 << i
			order = append(order, index)
		}
	}
	if len(order) == len(layout) {
		for i, index := range order {
			if index != i {
				return mask, order, nil
			}
		}
		return mask, nil, nil
	}
	if slices.Equal(layout, audio.LayoutFromMask(len(layout), 0)) {
		return 0, nil, nil
	}
	return 0, nil, errorf("%w: cannot describe channel layout %v", audio.ErrFormat, layout)
}
