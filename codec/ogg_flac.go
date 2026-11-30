package codec

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const oggFLACPrefix = "\x7fFLAC\x01\x00"

type oggFLACDecoder struct {
	oggAudioState
	*flacPacketDecoder
	total  uint64
	read   uint64
	layout audio.Layout
	order  []int
	planes [8][]int32
}

func readOggFLACStreamInfo(packet []byte) (flac.StreamHeader, error) {
	if len(packet) != 9+8+flac.StreamInfoSize || string(packet[:7]) != oggFLACPrefix {
		return flac.StreamHeader{}, audio.ErrUnsupportedFormat
	}
	return flac.ReadStreamHeader(bytes.NewReader(packet[9:]))
}

func readOggFLACHeaders(packets *oggPackets) (flac.StreamHeader, []byte, error) {
	first, err := readOggHeaderPacket(packets)
	if err != nil {
		return flac.StreamHeader{}, nil, err
	}
	header, err := readOggFLACStreamInfo(first)
	if err != nil {
		return flac.StreamHeader{}, nil, err
	}
	count := int(binary.BigEndian.Uint16(first[7:9]))
	metadata := bytes.Clone(first[9:])
	last := header.LastMetadata
	actual := 0
	for ; !last && actual < 4096; actual++ {
		packet, err := packets.next()
		if err != nil {
			return flac.StreamHeader{}, nil, oggRequired(err)
		}
		data := packet.data
		if len(data) < 4 || int(binary.BigEndian.Uint32(data[:4])&0xffffff) != len(data)-4 {
			return flac.StreamHeader{}, nil, errors.New("invalid Ogg FLAC metadata block length")
		}
		last = data[0]&0x80 != 0
		if last && (!packet.pageEnd || packet.granule != 0 || packets.segment != len(packets.page.laces)) {
			return flac.StreamHeader{}, nil, errors.New("invalid last Ogg FLAC metadata page")
		}
		metadata = append(metadata, data...)
	}
	if !last || count != 0 && count != actual {
		return flac.StreamHeader{}, nil, errors.New("invalid Ogg FLAC header packet count")
	}
	return header, metadata, nil
}

func readOggFLACTags(packets *oggPackets) (tagdata.Result, error) {
	_, metadata, err := readOggFLACHeaders(packets)
	if err != nil {
		return tagdata.Result{}, err
	}
	return flac.ReadTags(bytes.NewReader(metadata), int64(len(metadata)))
}

func openOggFLAC(ctx context.Context, packets *oggPackets) (*oggFLACDecoder, error) {
	header, metadata, err := readOggFLACHeaders(packets)
	if err != nil {
		return nil, err
	}
	decoder, err := newFLACPacketDecoder(header.StreamInfo)
	if err != nil {
		return nil, err
	}
	tags, _ := flac.ReadTags(bytes.NewReader(metadata), int64(len(metadata)))
	layout, order := flac.ChannelLayoutFromTags(header.Channels, tags)
	return &oggFLACDecoder{
		oggAudioState:     oggAudioState{ctx: ctx, packets: packets, tags: tags},
		flacPacketDecoder: decoder, total: header.TotalSamples,
		layout: layout, order: order,
	}, nil
}

func (d *oggFLACDecoder) PCMFormat() audio.Format {
	format := d.flacPacketDecoder.PCMFormat()
	format.Layout = slices.Clone(d.layout)
	return format
}

func (d *oggFLACDecoder) FrameCount() (int64, bool) { return int64(d.total), d.total != 0 }

func (d *oggFLACDecoder) NextBlock() (audio.Buffer[int32], error) {
	if d.terminal != nil {
		return nil, d.terminal
	}
	block, err := d.readBlock()
	if err != nil {
		d.terminal = err
	}
	return block, err
}

func (d *oggFLACDecoder) readBlock() (audio.Buffer[int32], error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	packet, err := d.packets.next()
	// Some muxers emit a zero-byte EOS packet after the last FLAC frame.
	if err == io.EOF || err == nil && packet.streamEnd && len(packet.data) == 0 {
		if d.total != 0 && d.read != d.total {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, io.EOF
	}
	if err != nil {
		return nil, err
	}
	block, err := d.Decode(packet.data)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	d.read += uint64(block.Frames())
	if d.total != 0 && (d.read > d.total || packet.streamEnd && d.read != d.total) {
		return nil, io.ErrUnexpectedEOF
	}
	if d.order == nil {
		return block, nil
	}
	for ch, filePlane := range d.order {
		d.planes[ch] = block[filePlane]
	}
	return audio.Buffer[int32](d.planes[:len(d.order)]), nil
}
