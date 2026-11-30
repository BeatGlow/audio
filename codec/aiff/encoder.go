package aiff

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
)

// PCM encodes classic AIFF with mono or stereo signed 8-, 16-, 24-, or 32-bit
// samples. A forward-only writer requires an exact frame count. Metadata
// items are unsupported.
type PCM struct{}

var _ audio.EncoderSpec = PCM{}

// OpenEncoder implements audio.EncoderSpec.
func (PCM) OpenEncoder(_ context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return aiff.OpenPCMEncoder(w, config)
}
