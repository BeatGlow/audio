package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
)

// OpenBackend opens one recognized native file for the audio registry.
func OpenBackend(ctx context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	native, err := openWithMetadata(ctx, r, metadataOptions{
		ICYInterval: cfg.ICYInterval, ICYStationName: cfg.ICYStationName, registered: cfg.FormatRegistered,
	}, nil)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	backend := audio.DecodeBackend{
		Format: native.PCMFormat(), Close: native.Close,
		Read: func() (any, error) {
			block, err := native.NextBlock()
			switch {
			case block.Int32 != nil:
				return audio.Block[int32](block.Int32), err
			case block.Float32 != nil:
				return audio.Block[float32](block.Float32), err
			case block.Float64 != nil:
				return audio.Block[float64](block.Float64), err
			default:
				return nil, err
			}
		},
		Metadata:            native.Metadata,
		TakeMetadataUpdates: native.TakeMetadataUpdates,
	}
	if d, ok := native.(audio.FrameCounter); ok {
		backend.FrameCount = d.FrameCount
	}
	if d, ok := native.(audio.FrameSeeker); ok {
		backend.SeekFrame = d.SeekFrame
	}
	return backend, nil
}

func init() {
	audio.RegisterSourceFormatProbe(readSourceFormat)
}
