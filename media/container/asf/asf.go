package asf

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the registered container name.
const Name = "asf"

// CodecWMA is the ID of the codec the container holds.
const CodecWMA media.CodecID = "wma"

// Container reads ASF files.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".wma", ".asf"} }

// Probe implements media.DemuxContainer. It checks the header Object's GUID
// and that its size field leaves room for the object list. It reads 30 bytes;
// a header that is cut short still counts, so that opening it reports the
// damage and not an unknown format.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [30]byte
	if size < int64(len(head)) {
		if media.CutShort(r, size, signature) {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return false, nil
	}
	return string(head[:16]) == signature && binary.LittleEndian.Uint64(head[16:]) >= uint64(len(head)), nil
}

func errorf(format string, args ...any) error {
	err := fmt.Errorf("asf: "+format, args...)
	if errors.Is(err, media.ErrUnsupported) || errors.Is(err, errUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
