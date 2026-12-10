package dsf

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
const Name = "dsf"

// CodecDSD is the ID of the codec the container holds.
const CodecDSD media.CodecID = "dsd"

// nativeID is the native ID of the stream.
const nativeID = "DSF"

// Container reads and writes DSF.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".dsf"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool { return id == CodecDSD }

// Probe implements media.DemuxContainer. It checks the signature, the
// header size and the format chunk's identifier. A file cut short after
// those still counts, so that opening it reports the truncation.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var prefix [32]byte
	if size < int64(len(prefix)) {
		if media.CutShort(r, size, dsd.DSFSignature) {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	if _, err := r.ReadAt(prefix[:], 0); err != nil {
		return false, nil
	}
	return string(prefix[:4]) == dsd.DSFSignature && prefix[4] == 28 &&
		string(prefix[28:32]) == "fmt ", nil
}

func errorf(format string, args ...any) error {
	err := fmt.Errorf("dsf: "+format, args...)
	if errors.Is(err, media.ErrUnsupported) || errors.Is(err, dsd.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
