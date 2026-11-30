package wave

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

// PCM encodes classic RIFF/WAVE with mono or stereo integer PCM. It accepts
// unsigned 8-bit and signed 16-, 24-, and 32-bit samples. A forward-only
// writer requires an exact frame count. Metadata items are unsupported.
type PCM struct{}

var _ audio.EncoderSpec = PCM{}

// OpenEncoder implements audio.EncoderSpec.
func (PCM) OpenEncoder(_ context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return iffchunks.OpenWAVEEncoder(w, config)
}
