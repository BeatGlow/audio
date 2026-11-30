package mp3

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mp3"
)

// CBR encodes Float32 PCM in [-1, 1] as MPEG-1 Layer III at 44.1 or 48 kHz.
// It accepts the standard mono or stereo layout and writes ID3v2.4 metadata
// and an Info frame carrying the gapless sample count.
// Supply a positive input frame count for a forward-only writer. A seekable
// writer also supports an unknown frame count.
type CBR struct {
	// BitrateKbps is a listed MPEG-1 Layer III bitrate. Zero selects 192 kb/s.
	BitrateKbps int
}

var _ audio.EncoderSpec = CBR{}

// OpenEncoder implements audio.EncoderSpec.
func (c CBR) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	if pcm.Encoding.Kind != audio.FloatPCM || pcm.Encoding.Bits != 32 {
		return nil, fmt.Errorf("%w: MP3 encoder requires Float32 PCM", audio.ErrFormat)
	}
	if !slices.Equal(pcm.Layout, audio.MonoLayout) && !slices.Equal(pcm.Layout, audio.StereoLayout) {
		return nil, fmt.Errorf("%w: unsupported MP3 speaker layout %v", audio.ErrFormat, pcm.Layout)
	}
	bitrate := c.BitrateKbps
	if bitrate == 0 {
		bitrate = 192
	}
	return mp3.NewMPEG1FileEncoder(ctx, w, bitrate, config)
}
