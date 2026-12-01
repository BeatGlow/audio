package bitstream

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// SACDFormat identifies a Super Audio CD image.
const SACDFormat = "SACD"

// IsSACDImage reports whether a seekable input has an SACD disc signature.
func IsSACDImage(input io.Reader) bool {
	seeker, ok := input.(io.ReadSeeker)
	if !ok {
		return false
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil || start < 0 {
		return false
	}
	reader := tagdata.ReaderAt(seeker)
	var signature [8]byte
	// LSN 510 in plain, 2064-byte and 2054-byte sectors, in detection order.
	for _, offset := range [...]int64{510 * 2048, 510*2064 + 12, 510*2054 + 6} {
		if start > math.MaxInt64-offset-int64(len(signature)) {
			continue
		}
		if _, err := reader.ReadAt(signature[:], start+offset); err == nil && string(signature[:]) == "SACDMTOC" {
			return true
		}
	}
	return false
}

// OpenSACDBackend opens an SACD image and applies disc track selection.
func OpenSACDBackend(ctx context.Context, input io.Reader, config audio.DecodeConfig) (audio.DecodeBackend, error) {
	seeker, ok := input.(io.ReadSeeker)
	if !ok {
		return audio.DecodeBackend{}, audio.ErrSeekRequired
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", SACDFormat, err)
	}
	end, err := seeker.Seek(0, io.SeekEnd)
	_, restoreErr := seeker.Seek(start, io.SeekStart)
	if err := errors.Join(err, restoreErr); err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", SACDFormat, err)
	}
	if start < 0 || end <= start {
		return audio.DecodeBackend{}, io.ErrUnexpectedEOF
	}
	var decodeOptions []audio.DecodeOption
	if track, selected := config.Track(); selected {
		decodeOptions = append(decodeOptions, audio.WithTrack(track))
	}
	section := io.NewSectionReader(tagdata.ReaderAt(seeker), start, end-start)
	source, err := dsd.OpenSACD(ctx, section, section.Size(), dsd.SACDOptions{}, decodeOptions...)
	if err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", SACDFormat, err)
	}
	backend, err := dsdSourceBackend(ctx, source, config.SampleRate)
	if err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", SACDFormat, errors.Join(err, source.Close()))
	}
	return backend, nil
}
