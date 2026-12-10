package matroska

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/internal/xiph"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	tvorbis "github.com/BeatGlow/audio/tag/vorbis"
)

// trackSpec is how a muxer writes a stream as a track.
type trackSpec struct {
	id          string
	private     []byte
	rate        int
	channels    int
	bitDepth    int
	seekPreRoll time.Duration
}

// mapping ties one codec to its Matroska CodecIDs. The demuxer gives
// Identify a native stream whose first header is CodecPrivate, followed by
// the first packets of the track when leadIn asks for them, whose Format
// holds the Audio element (rate, channel count, BitDepth) and whose Delay is
// CodecDelay in nanoseconds.
type mapping struct {
	codec    media.CodecID
	identify func(n media.NativeStream) (media.Stream, bool)
	describe func(s media.Stream) (trackSpec, []int, error)
	// leadIn returns how many packets Identify wants for a native ID, or
	// zero when the mapping does not take the ID.
	leadIn func(id string) int
	// timing returns the length in ticks of a packet of the stream, or nil.
	timing func(s media.Stream) func([]byte) (int64, bool)
	// sync reports whether decoding of the stream can start at a packet. A
	// nil sync means every packet.
	sync func(packet []byte) bool
	// exact reports that the decoder emits as many frames as the packets
	// last, so their total is the length of the stream.
	exact bool
}

func (m mapping) Container() string    { return Name }
func (m mapping) Codec() media.CodecID { return m.codec }

func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	s, ok := m.identify(n)
	if !ok {
		return media.Stream{}, media.NoMatch
	}
	s.Codec, s.NativeID = m.codec, n.ID
	return s, media.Matched
}

func (m mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != m.codec {
		return media.NativeStream{}, nil, fmt.Errorf("matroska: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	spec, planes, err := m.describe(s)
	if err != nil {
		return media.NativeStream{}, nil, err
	}
	return media.NativeStream{
		ID:      spec.id,
		Headers: [][]byte{spec.private},
		Format:  audio.Format{RateHz: spec.rate, Layout: slices.Clone(s.Format.Layout), Encoding: audio.Encoding{Bits: spec.bitDepth}},
	}, planes, nil
}

func errorf(format string, args ...any) error { return fmt.Errorf("matroska: "+format, args...) }

func init() {
	for _, m := range mappings() {
		media.RegisterMapping(m)
	}
}

func mappings() []mapping {
	var all []mapping
	for _, p := range pcmSpecs {
		all = append(all, pcmMapping(p))
	}
	return append(all, flacMapping(), alacMapping(), aacMapping(), opusMapping(), vorbisMapping(),
		dolbyMapping("ac3", "A_AC3", false), dolbyMapping("eac3", "A_EAC3", true),
		truehdMapping(), dtsMapping(), mp3Mapping(), ttaMapping())
}

func once(id string) func(string) int {
	return func(got string) int {
		if got == id {
			return 1
		}
		return 0
	}
}

// ---- PCM ----

type pcmSpec struct {
	codec media.CodecID
	width int
	kind  audio.Kind
	big   bool
}

var pcmSpecs = []pcmSpec{
	{"pcm-u8", 1, audio.UnsignedPCM, false},
	{"pcm-s16le", 2, audio.SignedPCM, false},
	{"pcm-s24le", 3, audio.SignedPCM, false},
	{"pcm-s32le", 4, audio.SignedPCM, false},
	{"pcm-s16be", 2, audio.SignedPCM, true},
	{"pcm-s24be", 3, audio.SignedPCM, true},
	{"pcm-s32be", 4, audio.SignedPCM, true},
	{"pcm-f32le", 4, audio.FloatPCM, false},
	{"pcm-f64le", 8, audio.FloatPCM, false},
}

const (
	nativePCMLittle = "A_PCM/INT/LIT"
	nativePCMBig    = "A_PCM/INT/BIG"
	nativePCMFloat  = "A_PCM/FLOAT/IEEE"
)

func (p pcmSpec) native() string {
	switch {
	case p.kind == audio.FloatPCM:
		return nativePCMFloat
	case p.big:
		return nativePCMBig
	}
	return nativePCMLittle
}

func (p pcmSpec) accepts(id string) bool {
	if p.width == 1 { // Eight-bit samples have no byte order.
		return id == nativePCMLittle || id == nativePCMBig
	}
	return id == p.native()
}

func pcmMapping(p pcmSpec) mapping {
	return mapping{
		codec: p.codec,
		identify: func(n media.NativeStream) (media.Stream, bool) {
			ch := len(n.Format.Layout)
			if !p.accepts(n.ID) || n.Format.Encoding.Bits != p.width*8 || n.Format.RateHz < 1 || ch < 1 || ch > 8 {
				return media.Stream{}, false
			}
			return media.Stream{
				Format: audio.Format{
					RateHz:   n.Format.RateHz,
					Layout:   audio.LayoutFromMask(ch, 0),
					Encoding: audio.Encoding{Kind: p.kind, Bits: p.width * 8},
				},
				TimeBase: n.Format.RateHz,
				Frames:   media.NoTime,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			f := s.Format
			ch := len(f.Layout)
			if ch < 1 || ch > 8 || f.RateHz < 1 || f.Encoding.Kind != p.kind || f.Encoding.Bits != p.width*8 {
				return trackSpec{}, nil, errorf("%w: %s cannot hold %d channels at %d Hz with %+v", audio.ErrFormat, p.codec, ch, f.RateHz, f.Encoding)
			}
			order, err := pcmOrder(f.Layout)
			if err != nil {
				return trackSpec{}, nil, err
			}
			return trackSpec{id: p.native(), rate: f.RateHz, channels: ch, bitDepth: p.width * 8}, order, nil
		},
		leadIn: func(id string) int { return 0 },
		timing: func(s media.Stream) func([]byte) (int64, bool) {
			frame := len(s.Format.Layout) * p.width
			return func(b []byte) (int64, bool) { return int64(len(b) / frame), len(b)%frame == 0 }
		},
		exact: true,
	}
}

// pcmOrder returns the planes of a layout in the stored order: the
// unmasked WAVE speaker order, nil when it is the layout's own.
func pcmOrder(layout audio.Layout) ([]int, error) {
	channels := len(layout)
	order := make([]int, channels)
	for i, speaker := range audio.LayoutFromMask(channels, 0) {
		input := slices.Index(layout, speaker)
		if input < 0 && channels == 1 && layout[0] == audio.FrontCenter {
			input = 0
		}
		if input < 0 {
			return nil, errorf("%w: unsupported PCM layout %v", audio.ErrFormat, layout)
		}
		order[i] = input
	}
	for i, p := range order {
		if i != p {
			return order, nil
		}
	}
	return nil, nil
}

// ---- FLAC ----

func flacMapping() mapping {
	return mapping{
		codec: "flac",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_FLAC" || len(n.Headers) == 0 {
				return media.Stream{}, false
			}
			private := n.Headers[0]
			body, _ := bytes.CutPrefix(private, []byte(flac.Signature))
			if len(body) != flac.StreamInfoSize {
				if len(body) < 4+flac.StreamInfoSize || binary.BigEndian.Uint32(body[:4])&0x7fffffff != flac.StreamInfoSize {
					return media.Stream{}, false
				}
				body = body[4 : 4+flac.StreamInfoSize]
			}
			info, err := flac.ParseStreamInfo(body)
			if err != nil || info.SampleRate == 0 || info.BitDepth < 4 {
				return media.Stream{}, false
			}
			layout := audio.LayoutFromMask(info.Channels, 0)
			if bytes.HasPrefix(private, []byte(flac.Signature)) && len(private) > 8+flac.StreamInfoSize {
				if tags, err := flac.ReadTags(bytes.NewReader(private), int64(len(private))); err == nil {
					layout, _ = flac.ChannelLayoutFromTags(info.Channels, tags)
				}
			}
			frames := media.NoTime
			if info.TotalSamples != 0 {
				frames = int64(info.TotalSamples)
			}
			return media.Stream{
				Config: bytes.Clone(body),
				Format: audio.Format{
					RateHz:   info.SampleRate,
					Layout:   layout,
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: info.BitDepth},
				},
				TimeBase: info.SampleRate,
				Frames:   frames,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			info, err := flac.ParseStreamInfo(s.Config)
			if err != nil {
				return trackSpec{}, nil, errorf("%w", err)
			}
			f := s.Format
			if f.Encoding.Kind != audio.SignedPCM || f.Encoding.Bits != info.BitDepth || len(f.Layout) != info.Channels || f.RateHz != info.SampleRate {
				return trackSpec{}, nil, errorf("%w: STREAMINFO disagrees with the stream format", audio.ErrFormat)
			}
			private, err := flacPrivate(s.Config, f.Layout)
			if err != nil {
				return trackSpec{}, nil, err
			}
			return trackSpec{id: "A_FLAC", private: private, rate: f.RateHz, channels: info.Channels, bitDepth: info.BitDepth}, nil, nil
		},
		leadIn: once("A_FLAC"),
		timing: func(media.Stream) func([]byte) (int64, bool) { return flacSamples },
		exact:  true,
	}
}

// flacPrivate builds CodecPrivate: the marker, STREAMINFO, and a comment
// block that records the channel mask and layout when the layout needs them.
func flacPrivate(info []byte, layout audio.Layout) ([]byte, error) {
	fileLayout, mask, err := flac.FileChannelLayout(layout)
	if err != nil {
		return nil, err
	}
	channels := len(layout)
	writeMask := !slices.Equal(fileLayout, audio.LayoutFromMask(channels, 0))
	var order string
	if writeMask && bits.OnesCount32(mask) < channels && !slices.Equal(layout, flac.LayoutFromChannelMask(channels, mask)) {
		b, err := json.Marshal(layout)
		if err != nil {
			return nil, err
		}
		order = string(b)
	}
	maskField := tvorbis.ReservedField{Name: flac.ChannelMaskTag}
	if writeMask {
		maskField.Value = fmt.Sprintf("0x%X", mask)
	}
	body, err := tvorbis.Encode(context.Background(), tag.Metadata{}, tvorbis.Options{
		NoArtwork: true,
		Reserved:  []tvorbis.ReservedField{maskField, {Name: flac.ChannelLayoutTag, Value: order}},
	})
	if err != nil {
		return nil, err
	}
	hasFields := maskField.Value != "" || order != ""
	out := []byte(flac.Signature)
	flag := byte(0)
	if !hasFields {
		flag = 0x80
	}
	out = append(out, flag, 0, 0, flac.StreamInfoSize)
	out = append(out, info...)
	if hasFields {
		out = append(out, 0x80|4, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
		out = append(out, body...)
	}
	return out, nil
}

// flacSamples reads the block size of a FLAC frame header.
func flacSamples(p []byte) (int64, bool) {
	if len(p) < 6 || p[0] != 0xff || p[1]&0xfe != 0xf8 {
		return 0, false
	}
	c := p[2] >> 4
	switch {
	case c == 1:
		return 192, true
	case c >= 2 && c <= 5:
		return 576 << (c - 2), true
	case c >= 8:
		return 256 << (c - 8), true
	case c == 6 || c == 7:
		i := 5
		if b := p[4]; b >= 0xc0 {
			i = 4 + bits.LeadingZeros8(^b)
		}
		if c == 6 && i < len(p) {
			return int64(p[i]) + 1, true
		}
		if c == 7 && i+1 < len(p) {
			return int64(binary.BigEndian.Uint16(p[i:])) + 1, true
		}
	}
	return 0, false
}

// ---- AAC ----

func aacMapping() mapping {
	return mapping{
		codec: "aac",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if !isAAC(n.ID) || len(n.Headers) == 0 || len(n.Headers[0]) == 0 {
				return media.Stream{}, false
			}
			asc := bytes.Clone(n.Headers[0])
			cfg, _ := mpeg4audio.ParseASC(asc)
			if cfg == nil || cfg.SamplingFrequency == 0 {
				return media.Stream{}, false
			}
			if cfg.SBR < 0 && len(n.Headers) > 1 {
				if resolved, err := heaac.ResolveSBR(cfg, n.Headers[1:]); err == nil && resolved != nil {
					if c, err := mpeg4audio.ParseASC(resolved); err == nil {
						asc, cfg = resolved, c
					}
				}
			}
			// A mono core with SBR and no PS signalling widens to stereo, but
			// only a track that declares two channels says so.
			if cfg.AllowsImplicitPS() && len(n.Format.Layout) != 2 && cfg.ChannelConfiguration == 1 {
				asc = mpeg4audio.MonoSBR(cfg)
				cfg, _ = mpeg4audio.ParseASC(asc)
			}
			channels := max(len(n.Format.Layout), 1)
			return media.Stream{
				Config: asc,
				Format: audio.Format{
					RateHz:   cfg.SamplingFrequency,
					Layout:   audio.LayoutFromMask(channels, 0),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
				},
				TimeBase: cfg.SamplingFrequency,
				Frames:   media.NoTime,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			if len(s.Config) == 0 || s.Format.RateHz < 1 || len(s.Format.Layout) < 1 {
				return trackSpec{}, nil, errorf("%w: AAC needs an AudioSpecificConfig", audio.ErrFormat)
			}
			return trackSpec{id: "A_AAC", private: s.Config, rate: s.Format.RateHz, channels: len(s.Format.Layout)}, nil, nil
		},
		leadIn: func(id string) int {
			if isAAC(id) {
				return heaac.ProbePackets
			}
			return 0
		},
		timing: func(s media.Stream) func([]byte) (int64, bool) {
			n := int64(1024)
			if cfg, _ := mpeg4audio.ParseASC(s.Config); cfg != nil && cfg.FrameLengthFlag {
				n = 960
			}
			return func([]byte) (int64, bool) { return n, true }
		},
		exact: true,
	}
}

func isAAC(id string) bool { return id == "A_AAC" || strings.HasPrefix(id, "A_AAC/") }

// ---- Opus ----

func opusMapping() mapping {
	return mapping{
		codec: "opus",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_OPUS" || len(n.Headers) == 0 {
				return media.Stream{}, false
			}
			head := n.Headers[0]
			d, err := opus.NewDecoder(head)
			if err != nil {
				return media.Stream{}, false
			}
			skip := d.PreSkip()
			if n.Delay != 0 {
				skip = scale(n.Delay, 48000, nanoseconds)
			}
			return media.Stream{
				Config:   bytes.Clone(head),
				Format:   d.PCMFormat(),
				TimeBase: 48000,
				PreSkip:  skip,
				Frames:   media.NoTime,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			head, err := xiph.ParseHead(s.Config)
			if err != nil {
				return trackSpec{}, nil, errorf("%w: invalid OpusHead: %v", audio.ErrFormat, err)
			}
			rate := head.InputRate
			if rate == 0 {
				rate = 48000
			}
			return trackSpec{id: "A_OPUS", private: s.Config, rate: rate, channels: head.Channels, seekPreRoll: 80 * time.Millisecond}, nil, nil
		},
		leadIn: func(string) int { return 0 },
		timing: func(media.Stream) func([]byte) (int64, bool) { return xiph.PacketTicks },
		exact:  true,
	}
}

// ---- Vorbis ----

func vorbisMapping() mapping {
	return mapping{
		codec: "vorbis",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_VORBIS" || len(n.Headers) == 0 {
				return media.Stream{}, false
			}
			h, err := xiph.Unlace(n.Headers[0], 3)
			if err != nil || len(h[0]) != 30 || string(h[0][:7]) != "\x01vorbis" || h[0][11] == 0 {
				return media.Stream{}, false
			}
			rate := int(binary.LittleEndian.Uint32(h[0][12:16]))
			if rate < 1 {
				return media.Stream{}, false
			}
			return media.Stream{
				Config: bytes.Clone(n.Headers[0]),
				Format: audio.Format{
					RateHz:   rate,
					Layout:   xiph.VorbisLayout(int(h[0][11])),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
				},
				TimeBase: rate,
				Frames:   media.NoTime,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			h, err := xiph.Unlace(s.Config, 3)
			if err != nil || len(h[0]) != 30 || string(h[0][:7]) != "\x01vorbis" {
				return trackSpec{}, nil, errorf("%w: invalid Xiph-laced Vorbis headers", audio.ErrFormat)
			}
			// The comment header is empty. The tags go in the Tags element.
			packet, err := tvorbis.EncodeVorbis(context.Background(), tag.Metadata{}, tvorbis.Options{NoArtwork: true})
			if err != nil {
				return trackSpec{}, nil, err
			}
			h[1] = packet
			return trackSpec{
				id: "A_VORBIS", private: xiph.Lace(h),
				rate: int(binary.LittleEndian.Uint32(h[0][12:16])), channels: int(h[0][11]),
			}, nil, nil
		},
		leadIn: func(string) int { return 0 },
	}
}

// ---- ALAC ----

// alacCookie returns the 24-byte ALACSpecificConfig held by CodecPrivate.
// The Matroska codec mapping stores it bare. Some writers keep the 12-byte
// "alac" atom header in front of it, which is dropped.
func alacCookie(private []byte) ([]byte, alac.PacketConfig, bool) {
	cookie := private
	if len(cookie) == alac.ConfigSize+12 && string(cookie[4:8]) == "alac" {
		cookie = cookie[12:]
	}
	if len(cookie) != alac.ConfigSize {
		return nil, alac.PacketConfig{}, false
	}
	cfg, err := alac.ParseMagicCookie(cookie)
	if err != nil || cfg.SampleRate == 0 || cfg.NumChannels == 0 || cfg.NumChannels > 8 || cfg.FrameLength == 0 {
		return nil, alac.PacketConfig{}, false
	}
	return cookie, cfg, true
}

func alacMapping() mapping {
	return mapping{
		codec: "alac",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_ALAC" || len(n.Headers) == 0 {
				return media.Stream{}, false
			}
			cookie, cfg, ok := alacCookie(n.Headers[0])
			if !ok || !alac.ValidDepth(int(cfg.BitDepth)) {
				return media.Stream{}, false
			}
			if ch := len(n.Format.Layout); ch != 0 && ch != int(cfg.NumChannels) {
				return media.Stream{}, false
			}
			return media.Stream{
				Config: bytes.Clone(cookie),
				Format: audio.Format{
					RateHz:   int(cfg.SampleRate),
					Layout:   alac.PCMLayout(int(cfg.NumChannels)),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: int(cfg.BitDepth)},
				},
				TimeBase: int(cfg.SampleRate),
				Frames:   media.NoTime,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			cookie, cfg, ok := alacCookie(s.Config)
			if !ok || len(s.Config) != alac.ConfigSize {
				return trackSpec{}, nil, errorf("%w: ALAC configuration of %d bytes", audio.ErrFormat, len(s.Config))
			}
			f := s.Format
			if f.RateHz != int(cfg.SampleRate) || len(f.Layout) != int(cfg.NumChannels) || f.Encoding.Kind != audio.SignedPCM || f.Encoding.Bits != int(cfg.BitDepth) {
				return trackSpec{}, nil, errorf("%w: the ALAC configuration disagrees with the stream format", audio.ErrFormat)
			}
			return trackSpec{id: "A_ALAC", private: bytes.Clone(cookie), rate: f.RateHz, channels: len(f.Layout), bitDepth: f.Encoding.Bits}, nil, nil
		},
		leadIn: once("A_ALAC"),
		timing: func(s media.Stream) func([]byte) (int64, bool) {
			_, cfg, ok := alacCookie(s.Config)
			if !ok {
				return nil
			}
			return func(p []byte) (int64, bool) { return alacSamples(p, int64(cfg.FrameLength)) }
		},
		exact: true,
	}
}

// alacSamples reads the length of an ALAC packet from the header of its
// first element: the configured frame length, or the sample count a short
// last packet states. Elements 0, 1 and 3 are the single, pair and LFE
// channel elements. A packet that opens with another element has no length
// to read here.
func alacSamples(p []byte, frameLength int64) (int64, bool) {
	// 3 bits element type, 4 bits instance tag, 12 zero bits, then 4 bits of
	// flags: partial frame, two shifted-byte bits and the escape bit. A
	// partial frame follows with a 32-bit sample count.
	if len(p) < 3 {
		return 0, false
	}
	if kind := bitField(p, 0, 3); kind != 0 && kind != 1 && kind != 3 {
		return 0, false
	}
	if bitField(p, 7, 12) != 0 {
		return 0, false
	}
	if bitField(p, 19, 1) == 0 {
		return frameLength, true
	}
	if len(p) < 7 {
		return 0, false
	}
	n := int64(bitField(p, 23, 32))
	return n, n > 0 && n <= frameLength
}

// bitField reads n bits, at most 32, from a bit offset in big-endian order.
// The caller keeps the field inside the data.
func bitField(p []byte, pos, n int) uint64 {
	var v uint64
	for i := range n {
		bit := pos + i
		v = v<<1 | uint64(p[bit/8]>>(7-bit%8)&1)
	}
	return v
}

// ---- Dolby, DTS, MP3: formats that the first packet tells ----

func dolbyMapping(codec media.CodecID, id string, enhanced bool) mapping {
	return mapping{
		codec: codec,
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != id || len(n.Headers) < 2 {
				return media.Stream{}, false
			}
			d, err := dolby.NewDecoder(n.Headers[1], enhanced)
			if err != nil {
				return media.Stream{}, false
			}
			f := d.PCMFormat()
			return media.Stream{Format: f, TimeBase: f.RateHz, Frames: media.NoTime}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			return plainSpec(id, s)
		},
		leadIn: once(id),
		timing: func(media.Stream) func([]byte) (int64, bool) {
			if !enhanced {
				return func(p []byte) (int64, bool) { return 1536, len(p) > 2 && p[0] == 0x0b && p[1] == 0x77 }
			}
			return eac3Ticks
		},
		exact: true,
	}
}

// eac3Ticks reads the block count of an independent E-AC-3 syncframe.
func eac3Ticks(p []byte) (int64, bool) {
	if len(p) < 5 || p[0] != 0x0b || p[1] != 0x77 {
		return 0, false
	}
	blocks := int64(6)
	if p[4]>>6 != 3 {
		blocks = [4]int64{1, 2, 3, 6}[p[4]>>4&3]
	}
	return 256 * blocks, true
}

func plainSpec(id string, s media.Stream) (trackSpec, []int, error) {
	if s.Format.RateHz < 1 || len(s.Format.Layout) < 1 || len(s.Format.Layout) > 255 {
		return trackSpec{}, nil, errorf("%w: invalid format for %s", audio.ErrFormat, id)
	}
	return trackSpec{id: id, rate: s.Format.RateHz, channels: len(s.Format.Layout)}, nil, nil
}

func truehdMapping() mapping {
	return mapping{
		codec: "truehd",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_TRUEHD" || len(n.Headers) < 2 {
				return media.Stream{}, false
			}
			var d truehd.Decoder
			if _, err := d.Decode(n.Headers[1]); err != nil {
				return media.Stream{}, false
			}
			f := d.PCMFormat()
			return media.Stream{Format: f, TimeBase: f.RateHz, Frames: media.NoTime}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) { return plainSpec("A_TRUEHD", s) },
		leadIn:   once("A_TRUEHD"),
		// A major sync starts an access unit that the decoder can open on.
		sync: func(p []byte) bool {
			return len(p) >= 8 && p[4] == 0xf8 && p[5] == 0x72 && p[6] == 0x6f && p[7]&0xfe == 0xba
		},
		timing: func(s media.Stream) func([]byte) (int64, bool) {
			var n int64
			switch s.Format.RateHz {
			case 44100, 48000:
				n = 40
			case 88200, 96000:
				n = 80
			case 176400, 192000:
				n = 160
			default:
				return nil
			}
			return func([]byte) (int64, bool) { return n, true }
		},
	}
}

func dtsMapping() mapping {
	return mapping{
		codec: "dts",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if !isDTS(n.ID) || len(n.Headers) < 2 {
				return media.Stream{}, false
			}
			d, err := dts.NewDecoder(n.Headers[1])
			if err != nil {
				return media.Stream{}, false
			}
			f := d.PCMFormat()
			return media.Stream{Format: f, TimeBase: f.RateHz, Frames: media.NoTime}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) { return plainSpec("A_DTS", s) },
		leadIn: func(id string) int {
			if isDTS(id) {
				return 1
			}
			return 0
		},
	}
}

func isDTS(id string) bool { return id == "A_DTS" || strings.HasPrefix(id, "A_DTS/") }

func mp3Mapping() mapping {
	return mapping{
		codec: "mp3",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_MPEG/L3" {
				return media.Stream{}, false
			}
			rate, channels := n.Format.RateHz, len(n.Format.Layout)
			if len(n.Headers) > 1 {
				if r, c, ok := mp3Header(n.Headers[1]); ok {
					rate, channels = r, c
				}
			}
			if rate < 1 || channels < 1 || channels > 2 {
				return media.Stream{}, false
			}
			return media.Stream{
				Format:   audio.Format{RateHz: rate, Layout: audio.LayoutFromMask(channels, 0), Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}},
				TimeBase: rate,
				Frames:   media.NoTime,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) { return plainSpec("A_MPEG/L3", s) },
		leadIn:   once("A_MPEG/L3"),
		timing: func(media.Stream) func([]byte) (int64, bool) {
			return func(p []byte) (int64, bool) {
				if _, _, ok := mp3Header(p); !ok {
					return 0, false
				}
				if p[1]>>3&3 == 3 {
					return 1152, true
				}
				return 576, true
			}
		},
		exact: true,
	}
}

// mp3Header reads the rate and channel count of a Layer III frame header.
func mp3Header(p []byte) (rate, channels int, ok bool) {
	if len(p) < 4 || p[0] != 0xff || p[1]&0xe0 != 0xe0 || p[1]>>1&3 != 1 {
		return 0, 0, false
	}
	index := p[2] >> 2 & 3
	if index == 3 {
		return 0, 0, false
	}
	var rates [3]int
	switch p[1] >> 3 & 3 {
	case 3:
		rates = [3]int{44100, 48000, 32000}
	case 2:
		rates = [3]int{22050, 24000, 16000}
	case 0:
		rates = [3]int{11025, 12000, 8000}
	default:
		return 0, 0, false
	}
	channels = 2
	if p[3]>>6 == 3 {
		channels = 1
	}
	return rates[index], channels, true
}

// leadInFor returns how many packets the registered mappings want for a
// native codec ID.
func leadInFor(id string) int {
	want := 0
	for _, m := range media.Mappings(Name) {
		if l, ok := m.(interface{ lead(string) int }); ok {
			want = max(want, l.lead(id))
		}
	}
	return want
}

func (m mapping) lead(id string) int { return m.leadIn(id) }

// timingFor returns the packet timer of a stream and whether its total is
// the length of the stream.
func timingFor(s media.Stream) (func([]byte) (int64, bool), bool) {
	for _, m := range media.Mappings(Name) {
		if m.Codec() != s.Codec {
			continue
		}
		if mm, ok := m.(mapping); ok && mm.timing != nil {
			return mm.timing(s), mm.exact
		}
	}
	return nil, false
}

// specFor describes a stream as a track for the muxer. A mapping from
// another package describes only its native ID, CodecPrivate and format.
func specFor(s media.Stream) (trackSpec, []int, error) {
	for _, m := range media.Mappings(Name) {
		if m.Codec() != s.Codec {
			continue
		}
		if mm, ok := m.(mapping); ok {
			return mm.describe(s)
		}
		n, planes, err := m.Describe(s)
		if err != nil {
			return trackSpec{}, nil, err
		}
		spec := trackSpec{id: n.ID, rate: n.Format.RateHz, channels: len(n.Format.Layout), bitDepth: n.Format.Encoding.Bits}
		if len(n.Headers) > 0 {
			spec.private = n.Headers[0]
		}
		return spec, planes, nil
	}
	return trackSpec{}, nil, fmt.Errorf("matroska: %w: no mapping for codec %q", media.ErrUnsupported, s.Codec)
}

// syncFor returns the sync test of a stream, or nil when every packet syncs.
func syncFor(s media.Stream) func([]byte) bool {
	for _, m := range media.Mappings(Name) {
		if mm, ok := m.(mapping); ok && m.Codec() == s.Codec {
			return mm.sync
		}
	}
	return nil
}

// ---- TTA ----

// ttaHeaderSize is the TTA1 file header, which is the CodecPrivate of the
// track and the codec's Config. The blocks hold frames with their CRC and
// without the file header.
const ttaHeaderSize = 22

// ttaHeader builds a TTA1 header.
func ttaHeader(channels, bits, rate int, samples uint32) []byte {
	h := make([]byte, 0, ttaHeaderSize)
	h = append(h, "TTA1"...)
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint16(h, uint16(channels))
	h = binary.LittleEndian.AppendUint16(h, uint16(bits))
	h = binary.LittleEndian.AppendUint32(h, uint32(rate))
	h = binary.LittleEndian.AppendUint32(h, samples)
	return binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h))
}

// ttaFields reads a TTA1 header whose CRC is right.
func ttaFields(h []byte) (channels, bits, rate int, samples uint32, ok bool) {
	if len(h) != ttaHeaderSize || string(h[:4]) != "TTA1" || binary.LittleEndian.Uint16(h[4:]) != 1 ||
		crc32.ChecksumIEEE(h[:18]) != binary.LittleEndian.Uint32(h[18:]) {
		return 0, 0, 0, 0, false
	}
	le := binary.LittleEndian
	return int(le.Uint16(h[6:])), int(le.Uint16(h[8:])), int(le.Uint32(h[10:])), le.Uint32(h[14:]), true
}

func ttaValid(channels, bits, rate int) bool {
	return channels >= 1 && channels <= 8 && (bits == 8 || bits == 16 || bits == 24) && rate >= 1 && rate <= 0x7fffff
}

// ttaMapping maps A_TTA1. CodecPrivate is the TTA1 file header, as FFmpeg
// and the codec keep it. A track without one, or with a damaged one, gets a
// header made from the Audio element, with the length unknown; the codec then
// needs the length of its last frame from the block.
func ttaMapping() mapping {
	return mapping{
		codec: "tta",
		identify: func(n media.NativeStream) (media.Stream, bool) {
			if n.ID != "A_TTA1" {
				return media.Stream{}, false
			}
			channels, bits, rate := len(n.Format.Layout), n.Format.Encoding.Bits, n.Format.RateHz
			var samples uint32
			if len(n.Headers) > 0 {
				if c, b, r, s, ok := ttaFields(n.Headers[0]); ok {
					channels, bits, rate, samples = c, b, r, s
				}
			}
			if bits == 0 {
				bits = 16
			}
			if !ttaValid(channels, bits, rate) {
				return media.Stream{}, false
			}
			frames := media.NoTime
			if samples != 0 {
				frames = int64(samples)
			}
			return media.Stream{
				Config: ttaHeader(channels, bits, rate, samples),
				Format: audio.Format{
					RateHz:   rate,
					Layout:   audio.LayoutFromMask(channels, 0),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
				},
				TimeBase: rate,
				Frames:   frames,
			}, true
		},
		describe: func(s media.Stream) (trackSpec, []int, error) {
			channels, bits, rate, _, ok := ttaFields(s.Config)
			if !ok || !ttaValid(channels, bits, rate) {
				return trackSpec{}, nil, errorf("%w: invalid TTA1 header", audio.ErrFormat)
			}
			return trackSpec{id: "A_TTA1", private: s.Config, rate: rate, channels: channels, bitDepth: bits}, nil, nil
		},
		leadIn: once("A_TTA1"),
		// A frame is as long as the codec's frame time, except the last.
		timing: func(s media.Stream) func([]byte) (int64, bool) {
			n := int64(s.Format.RateHz) * 256 / 245
			return func(p []byte) (int64, bool) { return n, len(p) > 4 }
		},
	}
}
