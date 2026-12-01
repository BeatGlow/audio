package matroska

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
)

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "matroska-pcm",
			OpenEncoder: (PCM{}).OpenEncoder,
			Extensions:  []string{".mka", ".mkv"},
		},
		{
			Name:        "matroska-pcm-be",
			OpenEncoder: (PCM{BigEndian: true}).OpenEncoder,
			Extensions:  []string{".mka", ".mkv"},
		},
		{
			Name:        "matroska-float32",
			OpenEncoder: openFloatPCM(32),
			Extensions:  []string{".mka", ".mkv"},
		},
		{
			Name:        "matroska-float64",
			OpenEncoder: openFloatPCM(64),
			Extensions:  []string{".mka", ".mkv"},
		},
	} {
		audio.Register(reg)
	}
}

func openFloatPCM(bits int) audio.OpenEncoderFunc {
	return func(ctx context.Context, w io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
		encoding := cfg.PCMFormat().Encoding
		if encoding.Kind != audio.FloatPCM || encoding.Bits != bits {
			return nil, fmt.Errorf("%w: requires %d-bit float PCM", audio.ErrFormat, bits)
		}
		return (PCM{}).OpenEncoder(ctx, w, cfg)
	}
}
