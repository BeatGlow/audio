package bitstream

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/internal/dsd"
)

func openWavPackPCM(ctx context.Context, input io.Reader, rate int) (PCMDecoder, error) {
	source, err := dsd.OpenWavPackDSD(ctx, input)
	if err != nil {
		return nil, err
	}
	return openDSDPCM(ctx, source, rate)
}
