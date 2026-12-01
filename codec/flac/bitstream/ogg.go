// Package bitstream handles FLAC container mappings.
package bitstream

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio/internal/flac"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Identifier identifies FLAC audio.
const Identifier = "FLAC"

const oggFLACPrefix = "\x7fFLAC\x01\x00"

// OggDecoder reads decoded audio from a selected Ogg logical stream.
type OggDecoder struct {
	ctx      context.Context
	packets  *ogg.Reader
	tags     tagdata.Result
	terminal error
	*PacketDecoder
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
	return flac.ParseStreamHeader(packet[9:])
}

type oggFLACHeaders struct {
	stream flac.StreamHeader
	tags   tagdata.Result
	tagErr error
}

func readOggFLACHeaders(packets *ogg.Reader) (oggFLACHeaders, error) {
	var headers oggFLACHeaders
	first, err := packets.NextHeader()
	if err != nil {
		return headers, err
	}
	headers.stream, err = readOggFLACStreamInfo(first)
	if err != nil {
		return headers, err
	}
	count := int(binary.BigEndian.Uint16(first[7:9]))
	totalBytes := len(first) - 9
	last := headers.stream.LastMetadata
	actual := 0
	for ; !last && actual < 4096; actual++ {
		packet, err := packets.Next()
		if err != nil {
			return headers, oggRequired(err)
		}
		data := packet.Data
		if len(data) < 4 || int(binary.BigEndian.Uint32(data[:4])&0xffffff) != len(data)-4 {
			return headers, errors.New("invalid Ogg FLAC metadata block length")
		}
		if len(data) > flac.MetadataByteLimit-totalBytes {
			return headers, errors.New("metadata limit exceeded in Ogg FLAC headers")
		}
		totalBytes += len(data)
		last = data[0]&0x80 != 0
		if last && (!packet.PageEnd || packet.Granule != 0 || !packets.EndOfPage()) {
			return headers, errors.New("invalid last Ogg FLAC metadata page")
		}
		if headers.tagErr == nil {
			headers.tagErr = flac.ReadPacketTags(data, &headers.tags)
		}
	}
	if !last || count != 0 && count != actual {
		return headers, errors.New("invalid Ogg FLAC header packet count")
	}
	return headers, nil
}

// ReadOggTags reads metadata packets from a selected stream.
func ReadOggTags(packets *ogg.Reader) (tagdata.Result, error) {
	headers, err := readOggFLACHeaders(packets)
	if err != nil {
		return tagdata.Result{}, err
	}
	return headers.tags, headers.tagErr
}

// OpenOgg consumes the identification and metadata packets of a selected stream.
func OpenOgg(ctx context.Context, packets *ogg.Reader) (*OggDecoder, error) {
	headers, err := readOggFLACHeaders(packets)
	if err != nil {
		return nil, err
	}
	decoder, err := NewPacketDecoder(headers.stream.StreamInfo)
	if err != nil {
		return nil, err
	}
	layout, order := flac.ChannelLayoutFromTags(headers.stream.Channels, headers.tags)
	return &OggDecoder{
		ctx: ctx, packets: packets, tags: headers.tags,
		PacketDecoder: decoder, total: headers.stream.TotalSamples,
		layout: layout, order: order,
	}, nil
}

func (d *OggDecoder) PCMFormat() audio.Format {
	format := d.PacketDecoder.PCMFormat()
	format.Layout = slices.Clone(d.layout)
	return format
}

func (d *OggDecoder) FrameCount() (int64, bool) { return int64(d.total), d.total != 0 }

func (d *OggDecoder) NextBlock() (audio.Buffer[int32], error) {
	if d.terminal != nil {
		return nil, d.terminal
	}
	block, err := d.readBlock()
	if err != nil {
		d.terminal = err
	}
	return block, err
}

func (d *OggDecoder) readBlock() (audio.Buffer[int32], error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	packet, err := d.packets.Next()
	// Some muxers emit a zero-byte EOS packet after the last FLAC frame.
	if err == io.EOF || err == nil && packet.StreamEnd && len(packet.Data) == 0 {
		if d.total != 0 && d.read != d.total {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, io.EOF
	}
	if err != nil {
		return nil, err
	}
	block, err := d.Decode(packet.Data)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	d.read += uint64(block.Frames())
	if d.total != 0 && (d.read > d.total || packet.StreamEnd && d.read != d.total) {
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

// MetadataTags returns the tags from the Ogg headers.
func (d *OggDecoder) MetadataTags() tagdata.Result { return d.tags }

// BufferedInput reports bytes remaining in the current Ogg page.
func (d *OggDecoder) BufferedInput() int { return d.packets.Buffered() }

// Close releases playback state. The caller owns the source.
func (d *OggDecoder) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func oggRequired(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// InspectOgg reports the sample rate from a compatible identification packet.
func InspectOgg(packet []byte) int {
	header, err := readOggFLACStreamInfo(packet)
	if err == nil && header.MinBlockSize >= 16 && header.MaxBlockSize >= 16 {
		return header.SampleRate
	}
	return 0
}
