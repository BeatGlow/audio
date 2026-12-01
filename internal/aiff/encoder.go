package aiff

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aiff/header"
	"github.com/BeatGlow/audio/codec/iff"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/tag/id3/encode"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

// OpenPCMEncoder opens an AIFF or AIFF-C stream from PCM input.
func OpenPCMEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig, aifc bool, compression string) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	if len(pcm.Layout) == 0 || len(pcm.Layout) > MaxChannels ||
		pcm.RateHz <= 0 || pcm.RateHz > header.MaxSampleRate {
		return nil, fmt.Errorf("%w: AIFF channel count or sample rate out of range", audio.ErrFormat)
	}
	if aifc && compression == "" {
		compression = "NONE"
		if pcm.Encoding.Kind == audio.FloatPCM {
			compression = "fl32"
			if pcm.Encoding.Bits == 64 {
				compression = "fl64"
			}
		}
	}
	storage, name, err := pcmStorage(pcm.Encoding, compression)
	if err != nil {
		return nil, err
	}
	layout, err := encodeLayout(pcm.Layout)
	if err != nil {
		return nil, err
	}
	metadata, err := encode.Build(ctx, config)
	if err != nil {
		return nil, err
	}

	order := binary.BigEndian
	common := make([]byte, 18)
	order.PutUint16(common[0:], uint16(len(pcm.Layout)))
	order.PutUint16(common[6:], uint16(pcm.Encoding.Bits))
	// Extended precision has a biased exponent and an explicit integer bit.
	rate := uint64(pcm.RateHz)
	width := bits.Len64(rate)
	order.PutUint16(common[8:], uint16(16383+width-1))
	order.PutUint64(common[10:], rate<<(64-width))

	encodedHeader := []byte("FORM\x00\x00\x00\x00AIFF")
	if aifc {
		copy(encodedHeader[8:], header.AIFCFormat)
		encodedHeader = iffchunks.AppendChunk(encodedHeader, order, "FVER", order.AppendUint32(nil, 0xa2805140))
		common = append(common, compression...)
		common = append(common, byte(len(name)))
		common = append(common, name...)
		// AIFF-C pads the Pascal string itself to an even byte count.
		if (1+len(name))%2 != 0 {
			common = append(common, 0)
		}
	}
	frameCountAt := len(encodedHeader) + iff.HeaderSize + 2
	encodedHeader = iffchunks.AppendChunk(encodedHeader, order, "COMM", common)
	if len(layout) != 0 {
		encodedHeader = iffchunks.AppendChunk(encodedHeader, order, ChannelChunk, layout)
	}
	if len(metadata) != 0 {
		encodedHeader = iffchunks.AppendChunk(encodedHeader, order, wire.ChunkName, metadata)
	}
	dataSizeAt := len(encodedHeader) + 4
	encodedHeader = append(encodedHeader, "SSND\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	packets := compression == "ima4"
	container := iffchunks.PCMHeader{
		Bytes:       encodedHeader,
		MaxFileSize: math.MaxInt32 + 8,
		SetSizes: func(b []byte, fileSize, dataSize, frames int64) {
			if packets {
				// IMA4 COMM counts groups of channel packets.
				frames = dataSize / int64(len(pcm.Layout)*IMA4Bytes)
			}
			order.PutUint32(b[4:], uint32(fileSize-8))
			order.PutUint32(b[frameCountAt:], uint32(frames))
			order.PutUint32(b[dataSizeAt:], uint32(dataSize+8))
		},
	}
	if packets {
		return iffchunks.OpenPCMPacketEncoder(w, config, container,
			len(pcm.Layout)*IMA4Bytes, IMA4Frames, EncodeIMA4Packets)
	}
	return iffchunks.OpenPCMEncoder(w, config, storage, container)
}

func pcmStorage(encoding audio.Encoding, compression string) (iffchunks.PCMStorage, string, error) {
	storage := iffchunks.PCMStorage{Order: binary.BigEndian, Bits: encoding.Bits}
	var name string
	switch compression {
	case "fl32", "fl64":
		if encoding.Kind == audio.FloatPCM {
			switch {
			case compression == "fl32" && encoding.Bits == 32:
				return storage, "32-bit floating point", nil
			case compression == "fl64" && encoding.Bits == 64:
				return storage, "64-bit floating point", nil
			}
		}
		return storage, "", fmt.Errorf("%w: AIFF-C %s requires matching float input", audio.ErrFormat, compression)
	case "", "NONE":
		name = "not compressed"
	case "twos":
		name = "big-endian PCM"
	case "sowt":
		storage.Order = binary.LittleEndian
		name = "little-endian PCM"
	case "alaw", "ulaw", "ima4":
		if encoding.Kind != audio.SignedPCM || encoding.Bits != 16 {
			return storage, "", fmt.Errorf("%w: AIFF-C %s requires signed 16-bit PCM input", audio.ErrFormat, compression)
		}
		switch compression {
		case "alaw":
			storage.Bits, storage.Compand = 8, iffchunks.EncodeALaw
			return storage, "A-law 2:1", nil
		case "ulaw":
			storage.Bits, storage.Compand = 8, iffchunks.EncodeMuLaw
			return storage, "mu-law 2:1", nil
		default:
			return storage, "IMA 4:1", nil
		}
	default:
		return storage, "", fmt.Errorf("%w: AIFF-C compression %q", audio.ErrUnsupportedEncodeOption, compression)
	}
	if (compression == "twos" || compression == "sowt") && encoding.Bits != 16 {
		return storage, "", fmt.Errorf("%w: AIFF-C %s requires 16-bit PCM input", audio.ErrFormat, compression)
	}
	if encoding.Kind != audio.SignedPCM || encoding.Bits < 1 || encoding.Bits > 32 {
		return storage, "", fmt.Errorf("%w: AIFF integer PCM needs signed 1- to 32-bit input", audio.ErrFormat)
	}
	storage.Bits = (encoding.Bits + 7) &^ 7
	return storage, name, nil
}
