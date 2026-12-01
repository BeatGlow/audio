package bitstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	flacheader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/internal/flac"
)

// PacketDecoder decodes FLAC frames stored in container packets.
type PacketDecoder struct {
	info         flacheader.StreamInfo
	input        bytes.Reader
	reader       *flac.Reader
	frame        flac.Frame
	planes       [8][]int32
	layout       audio.Layout
	order        []int
	TotalSamples uint64 // STREAMINFO sample count when known.
}

// NewPacketDecoder initializes packet decoding from STREAMINFO.
func NewPacketDecoder(info flacheader.StreamInfo) (*PacketDecoder, error) {
	if info.SampleRate == 0 || info.BitDepth < 4 {
		return nil, fmt.Errorf("%w: invalid FLAC STREAMINFO rate or bit depth", audio.ErrUnsupportedFormat)
	}
	d := &PacketDecoder{info: info}
	d.reader = flac.NewReaderSize(&d.input, 4<<10)
	return d, nil
}

func (d *PacketDecoder) PCMFormat() audio.Format {
	layout := slices.Clone(d.layout)
	if layout == nil {
		layout = audio.LayoutFromMask(d.info.Channels, 0)
	}
	return audio.Format{
		RateHz: d.info.SampleRate,
		Layout: layout,
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: d.info.BitDepth,
		},
	}
}

func (d *PacketDecoder) Decode(packet []byte) (audio.Buffer[int32], error) {
	d.input.Reset(packet)
	defer d.input.Reset(nil)
	d.reader.Reset(&d.input)
	if err := flac.Decode(d.reader, d.info, &d.frame); err != nil {
		switch {
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		case errors.Is(err, flacheader.ErrUnsupported):
			return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
		default:
			return nil, err
		}
	}
	if _, err := d.reader.ReadBits(8); err != io.EOF {
		return nil, errors.New("FLAC packet has bytes following the frame")
	}
	frame := &d.frame
	if frame.SampleRate != d.info.SampleRate || frame.BitsPerSample != d.info.BitDepth || len(frame.Channels) != d.info.Channels {
		return nil, errors.New("FLAC packet format disagrees with STREAMINFO")
	}
	if d.order == nil {
		copy(d.planes[:], frame.Channels)
	} else {
		for ch, source := range d.order {
			d.planes[ch] = frame.Channels[source]
		}
	}
	return audio.Buffer[int32](d.planes[:d.info.Channels]), nil
}

// SetChannelLayout sets the output layout and channel reordering.
func (d *PacketDecoder) SetChannelLayout(layout audio.Layout, order []int) {
	d.layout, d.order = layout, order
}
