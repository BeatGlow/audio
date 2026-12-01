// Package bitstream opens and inspects Apple Lossless audio.
package bitstream

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
)

// OpenMP4 opens the ALAC track in an MP4 source.
func OpenMP4(ctx context.Context, input io.Reader) (*alac.Decoder, error) {
	// Pass the original reader so ALAC can seek from the start of the MP4.
	decoder, err := alac.Open(ctx, input)
	if errors.Is(err, mp4.ErrNoALACTrack) {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return decoder, err
}
