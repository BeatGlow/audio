package codec

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
)

// RegisterBuiltinFormat installs a built-in file codec. Applications enable
// these codecs by importing their format packages. A name with no built-in
// codec panics.
func RegisterBuiltinFormat(name string) {
	switch name {
	case "WAVE":
		audio.RegisterFormatProbe(name, 12, iffchunks.Sniff, openBackend)
	case "AIFF":
		audio.RegisterFormat(name, "FORM????AIFF", openBackend)
		audio.RegisterFormat(name, "FORM????AIFC", openBackend)
	case CodecFLAC:
		audio.RegisterFormat(name, "fLaC", openBackend)
	case CodecMP3:
		audio.RegisterFormatProbe(name, 4, func(prefix []byte) bool {
			if len(prefix) < 4 {
				return false
			}
			frames, _ := mp3.FrameFormat(prefix)
			return string(prefix[:3]) == mp3.ID3Signature || frames != 0
		}, openBackend)
	case CodecAAC:
		audio.RegisterFormatProbe(name, 12, func(prefix []byte) bool {
			return len(prefix) >= 7 && (string(prefix[:3]) == "ID3" ||
				prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0 || mp4.Sniff(prefix))
		}, openBackend)
	case CodecALAC:
		audio.RegisterFormatProbe(name, 12, mp4.Sniff, openBackend)
	case "Matroska":
		audio.RegisterFormat(name, "\x1a\x45\xdf\xa3", openBackend)
	default:
		panic("codec: unknown built-in format " + name)
	}
}

func openBackend(ctx context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	native, err := openWithMetadata(ctx, r, metadataOptions{
		ICYInterval:    cfg.ICYInterval,
		ICYStationName: cfg.ICYStationName,
		registered:     cfg.FormatRegistered,
	}, nil)
	if err != nil {
		return audio.DecodeBackend{}, codecError("open", err)
	}
	backend := audio.DecodeBackend{
		Format: native.PCMFormat(),
		Close: func() error {
			return codecError("close", native.Close())
		},
		Read: func() (any, error) {
			block, err := native.NextBlock()
			return block, codecError("decode", err)
		},
		Metadata:            native.Metadata,
		TakeMetadataUpdates: native.TakeMetadataUpdates,
	}
	if d, ok := native.(audio.FrameCounter); ok {
		backend.FrameCount = d.FrameCount
	}
	if d, ok := native.(audio.FrameSeeker); ok {
		backend.SeekFrame = func(frame int64) error {
			return codecError("seek", d.SeekFrame(frame))
		}
	}
	return backend, nil
}

// Keep standard I/O and context sentinels directly comparable.
func codecError(operation string, err error) error {
	switch err {
	case nil, io.EOF, io.ErrUnexpectedEOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	default:
		return fmt.Errorf("codec: %s: %w", operation, err)
	}
}
