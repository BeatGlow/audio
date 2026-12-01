package bitstream

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dsd"
)

// SACDOptions selects an area and optional one-based track in an SACD.
// Use audio.WithTrack for a track selection that can also select pregap 0.
type SACDOptions = dsd.SACDOptions

// OpenSACD reads DSD from a Super Audio CD image or readable disc device.
// The input must expose decrypted SACD sectors. The caller owns input.
// Track selection follows the same audio.WithTrack semantics as audio CD.
func OpenSACD(ctx context.Context, input io.ReaderAt, size int64, options SACDOptions, decodeOptions ...audio.DecodeOption) (audio.DSDSource, error) {
	return dsd.OpenSACD(ctx, input, size, options, decodeOptions...)
}

// OpenSACDRemote plays a disc from a compatible SACD Ripper server.
// The source owns its network connection.
func OpenSACDRemote(ctx context.Context, address string, options SACDOptions, decodeOptions ...audio.DecodeOption) (audio.DSDSource, error) {
	return dsd.OpenSACDRemote(ctx, address, options, decodeOptions...)
}
