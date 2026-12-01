package header

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const oggFLACPrefix = "\x7fFLAC\x01\x00"

func readOggFLACStreamInfo(packet []byte) (StreamHeader, error) {
	if len(packet) != 9+8+StreamInfoSize || string(packet[:7]) != oggFLACPrefix {
		return StreamHeader{}, ErrUnsupported
	}
	return ParseStreamHeader(packet[9:])
}

// OggHeaders contains STREAMINFO and tags for one logical stream.
type OggHeaders struct {
	Stream   StreamHeader
	Tags     tagdata.Result
	TagError error
}

// ReadOggHeaders reads identification and metadata for a selected stream.
func ReadOggHeaders(packets *ogg.Reader) (OggHeaders, error) {
	var headers OggHeaders
	first, err := packets.NextHeader()
	if err != nil {
		return headers, err
	}
	headers.Stream, err = readOggFLACStreamInfo(first)
	if err != nil {
		return headers, err
	}
	count := int(binary.BigEndian.Uint16(first[7:9]))
	totalBytes := len(first) - 9
	last := headers.Stream.LastMetadata
	actual := 0
	for ; !last && actual < 4096; actual++ {
		packet, err := packets.Next()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return headers, err
		}
		data := packet.Data
		if len(data) < 4 || int(binary.BigEndian.Uint32(data[:4])&0xffffff) != len(data)-4 {
			return headers, errors.New("invalid Ogg FLAC metadata block length")
		}
		if len(data) > MetadataByteLimit-totalBytes {
			return headers, errors.New("metadata limit exceeded in Ogg FLAC headers")
		}
		totalBytes += len(data)
		last = data[0]&0x80 != 0
		if last && (!packet.PageEnd || packet.Granule != 0 || !packets.EndOfPage()) {
			return headers, errors.New("invalid last Ogg FLAC metadata page")
		}
		if headers.TagError == nil {
			headers.TagError = ReadPacketTags(data, &headers.Tags)
		}
	}
	if !last || count != 0 && count != actual {
		return headers, errors.New("invalid Ogg FLAC header packet count")
	}
	return headers, nil
}

// ReadOggTags reads metadata packets from a selected stream.
func ReadOggTags(packets *ogg.Reader) (tagdata.Result, error) {
	headers, err := ReadOggHeaders(packets)
	if err != nil {
		return tagdata.Result{}, err
	}
	return headers.Tags, headers.TagError
}

// InspectOgg reports the sample rate from a compatible identification packet.
func InspectOgg(packet []byte) int {
	header, err := readOggFLACStreamInfo(packet)
	if err == nil && header.MinBlockSize >= 16 && header.MaxBlockSize >= 16 {
		return header.SampleRate
	}
	return 0
}
