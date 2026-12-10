package ape

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the registered container name.
const Name = "ape"

// CodecAPE is the ID of the codec the container holds.
const CodecAPE media.CodecID = "ape"

// Container reads Monkey's Audio files.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".ape", ".mac"} }

// Probe implements media.DemuxContainer. It checks the magic and the
// version, and then the header. A header cut short still counts, so that
// opening it reports a truncated file and not an unknown format, as does
// a compression level or sample format the decoder lacks. A damaged
// header does not.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [6]byte
	if size < int64(len(prefix)) {
		if media.CutShort(r, size, "MAC ") {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(prefix[:], 0); err != nil {
		return false, nil
	}
	if !ape.MatchPrefix(prefix[:]) || !ape.SupportedVersion(int(prefix[4])|int(prefix[5])<<8) {
		return false, nil
	}
	_, err := ape.Read(r, size)
	return err == nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ape.ErrUnsupported), nil
}

func errorf(format string, args ...any) error {
	err := fmt.Errorf("ape: "+format, args...)
	if errors.Is(err, media.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
