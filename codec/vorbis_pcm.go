package codec

import (
	"encoding/binary"
	"fmt"

	"github.com/stubbedev/lys-lib/media/vorbis"

	"github.com/BeatGlow/audio"
)

type vorbisPCM struct {
	decoder *vorbis.Decoder
	format  audio.Format
	samples []int16
	planes  audio.Buffer[int32]
}

func newVorbisPCM(headers [3][]byte) (*vorbisPCM, error) {
	if inspectVorbisIdentification(headers[0]).Codec == "" {
		return nil, audio.ErrUnsupportedFormat
	}
	decoder, err := vorbis.NewDecoder(headers[0], headers[1], headers[2])
	if err != nil {
		return nil, err
	}
	return &vorbisPCM{
		decoder: decoder,
		format: audio.Format{
			RateHz:   decoder.SampleRate(),
			Layout:   VorbisLayout(decoder.Channels()),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		},
	}, nil
}

func inspectVorbisIdentification(packet []byte) SourceFormat {
	if len(packet) != 30 || string(packet[:7]) != "\x01vorbis" ||
		binary.LittleEndian.Uint32(packet[7:11]) != 0 || packet[11] == 0 || packet[29]&1 == 0 {
		return SourceFormat{}
	}
	shortBlock := packet[28] & 15
	longBlock := packet[28] >> 4
	if shortBlock < 6 || longBlock > 13 || shortBlock > longBlock {
		return SourceFormat{}
	}
	return sourceFormat(CodecVorbis, int(binary.LittleEndian.Uint32(packet[12:16])))
}

func newMatroskaVorbis(private []byte) (*vorbisPCM, error) {
	var headers [3][]byte
	if len(private) == 0 || private[0] != byte(len(headers)-1) {
		return nil, fmt.Errorf("vorbis: invalid Matroska codec private header count")
	}
	// Xiph lacing stores the lengths of the first two headers in base 255.
	lengths := [2]int{}
	pos := 1
	for i := range lengths {
		for {
			if pos == len(private) {
				return nil, fmt.Errorf("vorbis: truncated Matroska codec private lacing")
			}
			size := private[pos]
			pos++
			lengths[i] += int(size)
			if size != 255 {
				break
			}
		}
	}
	for i, size := range lengths {
		if size > len(private)-pos {
			return nil, fmt.Errorf("vorbis: truncated Matroska codec private header")
		}
		headers[i] = private[pos : pos+size]
		pos += size
	}
	headers[2] = private[pos:]
	return newVorbisPCM(headers)
}

func (d *vorbisPCM) PCMFormat() audio.Format { return d.format.Clone() }

func (d *vorbisPCM) Decode(packet []byte) (audio.Buffer[int32], error) {
	samples, err := d.decoder.Decode(d.samples[:0], packet)
	if err != nil {
		return nil, err
	}
	d.samples = samples
	if len(samples) == 0 {
		return nil, nil
	}
	return d.planar(samples), nil
}

func (d *vorbisPCM) planar(samples []int16) audio.Buffer[int32] {
	channels := len(d.format.Layout)
	d.planes = resizePlanes(d.planes, channels, len(samples)/channels)
	for ch, plane := range d.planes {
		for i := range plane {
			plane[i] = int32(samples[i*channels+ch])
		}
	}
	return d.planes
}

// VorbisLayout returns the Vorbis I speaker order for one through eight
// channels, or discrete channel labels for larger layouts.
func VorbisLayout(channels int) audio.Layout {
	switch channels {
	case 3:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight}
	case 5:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight}
	case 6:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	case 7:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.SideLeft, audio.SideRight, audio.BackCenter, audio.Subwoofer}
	case 8:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	default:
		return audio.LayoutFromMask(channels, 0)
	}
}
