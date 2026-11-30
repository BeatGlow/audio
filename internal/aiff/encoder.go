package aiff

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
)

const maxSampleRate = 1_048_575

// OpenPCMEncoder opens an AIFF or AIFF-C PCM stream.
func OpenPCMEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig, aifc bool, compression string) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	if len(pcm.Layout) == 0 || len(pcm.Layout) > MaxChannels ||
		pcm.RateHz <= 0 || pcm.RateHz > maxSampleRate {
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
	metadata, err := mp3.EncodeID3(ctx, config)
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

	header := []byte("FORM\x00\x00\x00\x00AIFF")
	if aifc {
		copy(header[8:], aifcForm)
		header = iffchunks.AppendChunk(header, order, "FVER", order.AppendUint32(nil, 0xa2805140))
		common = append(common, compression...)
		common = append(common, byte(len(name)))
		common = append(common, name...)
		// AIFF-C pads the Pascal string itself to an even byte count.
		if (1+len(name))%2 != 0 {
			common = append(common, 0)
		}
	}
	frameCountAt := len(header) + iffchunks.HeaderSize + 2
	header = iffchunks.AppendChunk(header, order, "COMM", common)
	if len(layout) != 0 {
		header = iffchunks.AppendChunk(header, order, ChannelChunk, layout)
	}
	if len(metadata) != 0 {
		header = iffchunks.AppendChunk(header, order, id3, metadata)
	}
	dataSizeAt := len(header) + 4
	header = append(header, "SSND\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	return iffchunks.OpenPCMEncoder(w, config, storage, iffchunks.PCMHeader{
		Bytes:       header,
		MaxFileSize: math.MaxInt32 + 8,
		SetSizes: func(b []byte, fileSize, dataSize, frames int64) {
			order.PutUint32(b[4:], uint32(fileSize-8))
			order.PutUint32(b[frameCountAt:], uint32(frames))
			order.PutUint32(b[dataSizeAt:], uint32(dataSize+8))
		},
	})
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
	default:
		return storage, "", fmt.Errorf("%w: AIFF-C compression %q", audio.ErrUnsupportedEncodeOption, compression)
	}
	if (compression == "twos" || compression == "sowt") && encoding.Bits != 16 {
		return storage, "", fmt.Errorf("%w: AIFF-C %s requires 16-bit PCM input", audio.ErrFormat, compression)
	}
	if encoding.Kind != audio.SignedPCM ||
		(encoding.Bits != 8 && encoding.Bits != 16 && encoding.Bits != 24 && encoding.Bits != 32) {
		return storage, "", fmt.Errorf("%w: AIFF integer PCM needs signed 8-, 16-, 24-, or 32-bit input", audio.ErrFormat)
	}
	return storage, name, nil
}
