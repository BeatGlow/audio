package dsdiff

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the registered container name.
const Name = "dsdiff"

// Codec IDs of the streams the container holds.
const (
	CodecDSD media.CodecID = "dsd"
	CodecDST media.CodecID = "dst"
)

// Native IDs: the compression type of the file.
const (
	nativeDSD = "DSD "
	nativeDST = "DST "
)

// Container reads DSDIFF.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{CodecDSD, nativeDSD})
	media.RegisterMapping(mapping{CodecDST, nativeDST})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".dff"} }

// Probe implements media.DemuxContainer. It checks the form and its type.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [dsd.DSDIFFPrefixSize]byte
	if size < int64(len(prefix)) {
		if media.CutShort(r, size, "FRM8") {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(prefix[:], 0); err != nil {
		return false, nil
	}
	return dsd.MatchDSDIFF(prefix[:]), nil
}

func errorf(format string, args ...any) error {
	err := fmt.Errorf("dsdiff: "+format, args...)
	if errors.Is(err, media.ErrUnsupported) || errors.Is(err, dsd.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
