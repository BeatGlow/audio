package wave

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
)

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "wav",
			OpenEncoder: (PCM{}).OpenEncoder,
			Extensions:  []string{".wav", ".wave"},
		},
		{
			Name:        "riff",
			OpenEncoder: (PCM{Container: RIFF}).OpenEncoder,
			Extensions:  []string{".wav", ".wave"},
		},
		{
			Name:        "rf64",
			OpenEncoder: (PCM{Container: RF64}).OpenEncoder,
			Extensions:  []string{".wav", ".wave", ".rf64"},
		},
		{
			Name:        "bw64",
			OpenEncoder: (PCM{Container: BW64}).OpenEncoder,
			Extensions:  []string{".wav", ".wave", ".bw64"},
		},
		{
			Name:        "wav-float32",
			OpenEncoder: openFloatPCM(32),
			Extensions:  []string{".wav", ".wave"},
		},
		{
			Name:        "wav-float64",
			OpenEncoder: openFloatPCM(64),
			Extensions:  []string{".wav", ".wave"},
		},
		{
			Name:        "wav-alaw",
			OpenEncoder: (ALaw{}).OpenEncoder,
			Extensions:  []string{".wav", ".wave"},
		},
		{
			Name:        "wav-mulaw",
			OpenEncoder: (MuLaw{}).OpenEncoder,
			Extensions:  []string{".wav", ".wave"},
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
