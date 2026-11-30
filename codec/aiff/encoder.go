package aiff

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
)

// PCM encodes AIFF with signed PCM from 1 to 32 bits. It supports
// multichannel layouts and ID3v2.4 tags and artwork. A forward-only writer
// requires an exact frame count.
type PCM struct{}

var _ audio.EncoderSpec = PCM{}

// OpenEncoder implements audio.EncoderSpec.
func (PCM) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return aiff.OpenPCMEncoder(ctx, w, config, false, "")
}

// Compression is the AIFF-C compression identifier.
type Compression string

const (
	None    Compression = "NONE" // Signed big-endian PCM.
	Twos    Compression = "twos" // Signed 16-bit big-endian PCM.
	Sowt    Compression = "sowt" // Signed 16-bit little-endian PCM.
	Float32 Compression = "fl32" // Big-endian IEEE float32.
	Float64 Compression = "fl64" // Big-endian IEEE float64.
	ALaw    Compression = "alaw" // G.711 A-law.
	MuLaw   Compression = "ulaw" // G.711 mu-law.
	IMA4    Compression = "ima4" // Apple IMA 4:1 ADPCM.
)

// AIFC encodes AIFF-C. With no Compression specified it chooses NONE, fl32,
// or fl64 from the input. It uses the same layout and metadata options as PCM.
// ALaw, MuLaw, and IMA4 accept signed 16-bit PCM. IMA4 pads the final group
// of 64 frames with zero PCM.
type AIFC struct {
	Compression Compression
}

var _ audio.EncoderSpec = AIFC{}

// OpenEncoder implements audio.EncoderSpec.
func (c AIFC) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return aiff.OpenPCMEncoder(ctx, w, config, true, string(c.Compression))
}
