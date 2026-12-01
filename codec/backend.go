package codec

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
)

// OpenBackend opens a built-in audio codec with its stream metadata.
func OpenBackend(ctx context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	native, format, err := openWithMetadata(ctx, r, metadataOptions{
		ICYInterval:         cfg.ICYInterval,
		sampleRate:          cfg.SampleRate,
		ICYStationName:      cfg.ICYStationName,
		registered:          cfg.FormatRegistered,
		matroskaPacketLimit: cfg.MatroskaPacketLimit(),
	}, nil)
	if err != nil {
		return audio.DecodeBackend{}, codecError("open", format, err)
	}
	backend := audio.DecodeBackend{
		Format: native.PCMFormat(),
		Close: func() error {
			return codecError("close", format, native.Close())
		},
		Read: func() (any, error) {
			block, err := native.NextBlock()
			return block, codecError("decode", format, err)
		},
		Metadata:            native.Metadata,
		TakeMetadataUpdates: native.TakeMetadataUpdates,
	}
	if d, ok := native.(audio.FrameCounter); ok {
		backend.FrameCount = d.FrameCount
	}
	if d, ok := native.(audio.FrameSeeker); ok {
		backend.SeekFrame = func(frame int64) error {
			return codecError("seek", format, d.SeekFrame(frame))
		}
	}
	return backend, nil
}

func codecError(operation, format string, err error) error {
	switch err {
	case nil, io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	}
	if format == "" {
		if err == io.ErrUnexpectedEOF {
			return err
		}
		return fmt.Errorf("codec: %s: %w", operation, err)
	}
	return fmt.Errorf("codec: %s %s: %w", operation, format, err)
}
