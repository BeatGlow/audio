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

// Identifier identifies Apple Lossless audio.
const Identifier = "ALAC"

// SampleRate reads the sample rate from an ALAC magic cookie.
func SampleRate(cookie []byte) int {
	config, err := alac.ParseMagicCookie(cookie)
	if err != nil {
		return 0
	}
	return int(config.SampleRate)
}

// OpenMP4 opens the ALAC track in an MP4 source.
func OpenMP4(ctx context.Context, input io.Reader) (*alac.Decoder, error) {
	// Pass the original reader so ALAC can seek from the start of the MP4.
	decoder, err := alac.Open(ctx, input)
	if errors.Is(err, mp4.ErrNoALACTrack) {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return decoder, err
}
