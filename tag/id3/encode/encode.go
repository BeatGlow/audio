// Package encode builds ID3 tags for audio encoders.
package encode

import (
	"context"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

// Build returns an ID3v2.4 tag using the encoder's metadata and strictness options.
func Build(ctx context.Context, cfg audio.EncodeConfig) ([]byte, error) {
	b, err := wire.Encode(ctx, cfg.Metadata(), cfg.StrictMetadata())
	if errors.Is(err, wire.ErrUnsupportedMetadata) {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedEncodeOption, err)
	}
	return b, err
}
