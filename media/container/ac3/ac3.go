package ac3

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3"
)

// Name is the registered container name.
const Name = "ac3"

// Codec IDs of the streams the container holds.
const (
	CodecAC3  media.CodecID = "ac3"
	CodecEAC3 media.CodecID = "eac3"
)

// Container reads standalone AC-3 and E-AC-3 streams.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{codec: CodecAC3})
	media.RegisterMapping(mapping{codec: CodecEAC3})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container. The extensions .ac3 and .eac3 name
// the codecs, and .ec3 is the E-AC-3 extension Dolby tools write. The
// container serves them all, because the first syncframe tells the codec.
func (Container) Extensions() []string { return []string{".ac3", ".eac3", ".ec3"} }

// Probe implements media.DemuxContainer. It accepts a first syncframe prefix
// whose size parses, so a CRC error or a feature the decoder lacks is
// reported when the input is opened, not as an unknown format.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [dolby.PrefixSize]byte
	if size < dolby.PrefixSize {
		return false, nil
	}
	if _, err := r.ReadAt(prefix[:], 0); err != nil {
		return false, nil
	}
	_, err := dolby.SyncframeSize(prefix[:])
	return err == nil || errors.Is(err, dolby.ErrUnsupported), nil
}

// errorf wraps an error with the container name. The decoder's unsupported
// errors match media.ErrUnsupported.
func errorf(format string, args ...any) error {
	err := fmt.Errorf("ac3: "+format, args...)
	if errors.Is(err, dolby.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
