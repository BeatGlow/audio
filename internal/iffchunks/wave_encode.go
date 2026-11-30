package iffchunks

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

// OpenWAVEEncoder opens a classic RIFF/WAVE integer PCM stream.
func OpenWAVEEncoder(w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	if err := ValidatePCMLayout(pcm); err != nil {
		return nil, err
	}
	encoding := pcm.Encoding
	unsigned8 := encoding.Kind == audio.UnsignedPCM && encoding.Bits == 8
	signedWord := encoding.Kind == audio.SignedPCM &&
		(encoding.Bits == 16 || encoding.Bits == 24 || encoding.Bits == 32)
	if !unsigned8 && !signedWord {
		return nil, fmt.Errorf("%w: WAVE PCM needs unsigned 8-bit or signed 16-, 24-, or 32-bit samples", audio.ErrFormat)
	}
	frameBytes := len(pcm.Layout) * (encoding.Bits / 8)
	if pcm.RateHz > math.MaxInt32 || uint64(pcm.RateHz)*uint64(frameBytes) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: WAVE sample rate or byte rate out of range", audio.ErrFormat)
	}

	order := binary.LittleEndian
	var body [baseFormat]byte
	order.PutUint16(body[0:], pcmTag)
	order.PutUint16(body[2:], uint16(len(pcm.Layout)))
	order.PutUint32(body[4:], uint32(pcm.RateHz))
	order.PutUint32(body[8:], uint32(uint64(pcm.RateHz)*uint64(frameBytes)))
	order.PutUint16(body[12:], uint16(frameBytes))
	order.PutUint16(body[14:], uint16(encoding.Bits))

	header := AppendChunk([]byte("RIFF\x00\x00\x00\x00WAVE"), order, "fmt ", body[:])
	dataSizeAt := len(header) + 4
	header = append(header, "data\x00\x00\x00\x00"...)
	return OpenPCMEncoder(w, config, order, PCMHeader{
		Bytes:        header,
		DataSizeAt:   dataSizeAt,
		MaxChunkSize: math.MaxUint32,
	})
}
