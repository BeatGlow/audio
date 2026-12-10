package truehd

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3"
)

// Name is the registered container name.
const Name = "truehd"

// CodecTrueHD is the ID of the codec the stream holds.
const CodecTrueHD media.CodecID = "truehd"

// Container reads standalone TrueHD streams.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".thd", ".truehd"} }

// Probe implements media.DemuxContainer. It accepts the major sync word at
// the start, or behind a timestamp header, so a
// damaged first access unit is reported when the input is opened, not as an
// unknown format.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [truehd.StreamPrefixSize]byte
	n, err := r.ReadAt(prefix[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, nil
	}
	return truehd.MatchPrefix(prefix[:n]), nil
}

// errorf wraps an error with the container name. The decoder's unsupported
// errors match media.ErrUnsupported, as audio does
// them, and media.ErrUnsupported.
func errorf(format string, args ...any) error {
	err := fmt.Errorf("truehd: "+format, args...)
	if errors.Is(err, truehd.ErrUnsupported) || errors.Is(err, media.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
