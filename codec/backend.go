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
	case CodecDSD:
		audio.RegisterInputFormat("SACD", isSACDImage, openSACDDecoder)
		audio.RegisterFormat(name, "DSD ", openBackend)
		audio.RegisterFormat(name, "FRM8????????DSD ", openBackend)
		audio.RegisterFormatProbe(name, wavPackHeaderSize, isWavPackDSD, openBackend)
	case CodecFLAC:
		audio.RegisterFormat(name, "fLaC", openBackend)
		audio.RegisterFormat(name, oggSignature, openBackend)
	case CodecAPE:
		audio.RegisterFormatProbe(name, 4, apeSignature, openBackend)
		audio.RegisterInputFormat(name, isLeadingID3APE, openBackend)
	case CodecMP3:
		audio.RegisterFormatProbe(name, 4, func(prefix []byte) bool {
			if len(prefix) < 4 {
				return false
			}
			return string(prefix[:3]) == mp3.ID3Signature || mp3.IsLayerIIIHeader(prefix)
		}, openBackend)

	case CodecAC3, CodecEAC3, CodecTrueHD:
		size := dolbyPrefixSize
		if name == CodecTrueHD {
			size = trueHDPrefixSize
		}
		audio.RegisterFormatProbe(name, size, func(prefix []byte) bool {
			return dolbyStreamHeader(prefix).format.Codec == name
		}, openBackend)
	case CodecAAC:
		audio.RegisterFormatProbe(name, 12, func(prefix []byte) bool {
			return len(prefix) >= 7 && (string(prefix[:3]) == "ID3" ||
				prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0 || mp4.Sniff(prefix))
		}, openBackend)
	case CodecOpus:
		audio.RegisterFormat(name, oggSignature, openBackend)
		audio.RegisterFormatProbe(name, 12, mp4.Sniff, openBackend)
	case CodecWMA:
		audio.RegisterFormat(name, asfHeaderGUID, openBackend)
	case CodecVorbis:
		audio.RegisterFormat(name, oggSignature, openBackend)
	case CodecALAC:
		audio.RegisterFormatProbe(name, 12, mp4.Sniff, openBackend)
	case "Matroska":
		audio.RegisterFormat(name, "\x1a\x45\xdf\xa3", openBackend)
	default:
		panic("codec: unknown built-in format " + name)
	}
}

func openBackend(ctx context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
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
