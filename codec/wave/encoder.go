package wave

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

// Container selects the WAVE size fields and file signature.
type Container string

const (
	Auto Container = ""     // Use RIFF when it fits and RF64 otherwise.
	RIFF Container = "RIFF" // Use 32-bit chunk sizes.
	RF64 Container = "RF64" // Always use RF64 with 64-bit sizes.
	BW64 Container = "BW64" // Always use BW64 with 64-bit sizes.
)

// PCM encodes little-endian integer or IEEE floating-point WAVE. It writes
// ID3v2.4 tags and artwork when supplied. A forward-only writer requires an
// exact frame count.
type PCM struct {
	Container Container
	// ContainerBits sets the integer storage width. Zero chooses the smallest
	// compatible width for the input's valid bits. Float uses its native width.
	ContainerBits int
}

var _ audio.EncoderSpec = PCM{}

// OpenEncoder implements audio.EncoderSpec.
func (p PCM) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return iffchunks.OpenWAVEEncoder(ctx, w, config, iffchunks.WAVEOptions{
		Container: string(p.Container), ContainerBits: p.ContainerBits,
	})
}

// ALaw encodes signed 16-bit PCM as 8-bit G.711 A-law WAVE.
// It uses the same frame count and metadata options as PCM.
type ALaw struct{ Container Container }

var _ audio.EncoderSpec = ALaw{}

// OpenEncoder implements audio.EncoderSpec.
func (a ALaw) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return iffchunks.OpenWAVEEncoder(ctx, w, config, iffchunks.WAVEOptions{
		Container: string(a.Container), ALaw: true,
	})
}

// MuLaw encodes signed 16-bit PCM as 8-bit G.711 mu-law WAVE.
// It uses the same frame count and metadata options as PCM.
type MuLaw struct{ Container Container }

var _ audio.EncoderSpec = MuLaw{}

// OpenEncoder implements audio.EncoderSpec.
func (m MuLaw) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return iffchunks.OpenWAVEEncoder(ctx, w, config, iffchunks.WAVEOptions{
		Container: string(m.Container), MuLaw: true,
	})
}
