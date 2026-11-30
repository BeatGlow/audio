package codec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/flac"
)

type flacPacketDecoder struct {
	info         flac.StreamInfo
	input        bytes.Reader
	reader       *flac.Reader
	frame        flac.Frame
	planes       [8][]int32
	layout       audio.Layout
	order        []int
	totalSamples uint64 // STREAMINFO sample count when known.
}

func newFLACPacketDecoder(info flac.StreamInfo) (*flacPacketDecoder, error) {
	if info.SampleRate == 0 || info.BitDepth < 4 {
		return nil, fmt.Errorf("%w: invalid FLAC STREAMINFO rate or bit depth", audio.ErrUnsupportedFormat)
	}
	d := &flacPacketDecoder{info: info}
	d.reader = flac.NewReaderSize(&d.input, 4<<10)
	return d, nil
}

func (d *flacPacketDecoder) PCMFormat() audio.Format {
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

func (d *flacPacketDecoder) Decode(packet []byte) (audio.Buffer[int32], error) {
	d.input.Reset(packet)
	defer d.input.Reset(nil)
	d.reader.Reset(&d.input)
	if err := flac.Decode(d.reader, d.info, &d.frame); err != nil {
		switch {
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		case errors.Is(err, flac.ErrUnsupported):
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
