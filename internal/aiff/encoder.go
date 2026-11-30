package aiff

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

// OpenPCMEncoder opens a classic AIFF integer PCM stream.
func OpenPCMEncoder(w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	if err := iffchunks.ValidatePCMLayout(pcm); err != nil {
		return nil, err
	}
	encoding := pcm.Encoding
	if encoding.Kind != audio.SignedPCM ||
		(encoding.Bits != 8 && encoding.Bits != 16 && encoding.Bits != 24 && encoding.Bits != 32) {
		return nil, fmt.Errorf("%w: AIFF PCM needs signed 8-, 16-, 24-, or 32-bit samples", audio.ErrFormat)
	}
	// Match the sample-rate range supported by the AIFF reader.
	if pcm.RateHz > 1_048_575 {
		return nil, fmt.Errorf("%w: AIFF sample rate out of range", audio.ErrFormat)
	}
	order := binary.BigEndian
	var common [18]byte
	order.PutUint16(common[0:], uint16(len(pcm.Layout)))
	order.PutUint16(common[6:], uint16(encoding.Bits))
	// The extended-precision sample rate has a biased exponent and an
	// explicit integer bit at the top of its 64-bit significand.
	rate := uint64(pcm.RateHz)
	width := bits.Len64(rate)
	order.PutUint16(common[8:], uint16(16383+width-1))
	order.PutUint64(common[10:], rate<<(64-width))

	header := []byte("FORM\x00\x00\x00\x00AIFF")
	frameCountAt := len(header) + iffchunks.HeaderSize + 2
	header = iffchunks.AppendChunk(header, order, "COMM", common[:])
	dataSizeAt := len(header) + 4
	header = append(header, "SSND\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	return iffchunks.OpenPCMEncoder(w, config, order, iffchunks.PCMHeader{
		Bytes:        header,
		DataSizeAt:   dataSizeAt,
		DataPrefix:   8,
		FrameCountAt: frameCountAt,
		MaxChunkSize: math.MaxInt32,
	})
}
