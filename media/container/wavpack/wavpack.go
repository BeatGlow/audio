package wavpack

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/wavpack"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the registered container name.
const Name = "wavpack"

// The IDs of the codecs the container holds.
const (
	CodecDSD     media.CodecID = "dsd"
	CodecWavPack media.CodecID = "wavpack"
)

// Container reads WavPack.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(dsdMapping{})
	media.RegisterMapping(pcmMapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".wv"} }

// Probe implements media.DemuxContainer. It accepts a first block with a
// valid header, of DSD or of a supported PCM version.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [wavpack.HeaderSize]byte
	if size < int64(len(prefix)) {
		if media.CutShort(r, size, "wvpk") {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(prefix[:], 0); err != nil {
		return false, nil
	}
	return wavpack.IsDSD(prefix[:]) || wavpack.IsPCM(prefix[:]), nil
}

func errorf(format string, args ...any) error {
	err := fmt.Errorf("wavpack: "+format, args...)
	if errors.Is(err, media.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
