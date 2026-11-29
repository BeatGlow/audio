package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
)

// OpenBackend opens one recognized native file for the audio registry.
func OpenBackend(ctx context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	native, err := openWithMetadata(ctx, r, metadataOptions{
		ICYInterval:    cfg.ICYInterval,
		ICYStationName: cfg.ICYStationName,
		registered:     cfg.FormatRegistered,
	}, nil)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	backend := audio.DecodeBackend{
		Format:              native.PCMFormat(),
		Close:               native.Close,
		Read:                native.NextBlock,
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
