package aac

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3"
)

// Name is the registered container name.
const Name = "adts"

// CodecAAC is the one codec the container holds.
const CodecAAC media.CodecID = "aac"

// Container reads and writes ADTS streams.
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
func (Container) Extensions() []string { return []string{".aac", ".adts"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool { return id == CodecAAC }

// Probe implements media.DemuxContainer. It accepts a first frame header
// that parses and, when the input holds the next frame's header, a second one
// at the frame's end. It accepts profiles other than AAC-LC, so that opening
// the file reports why it is not supported.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [mpeg4audio.ADTSHeaderSize]byte
	if size < mpeg4audio.ADTSHeaderSize {
		return false, nil
	}
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return false, nil
	}
	h, err := mpeg4audio.ParseADTS(head[:])
	if err != nil {
		return false, nil
	}
	next := int64(h.FrameLength)
	if size-next >= mpeg4audio.ADTSHeaderSize {
		if _, err := r.ReadAt(head[:], next); err != nil {
			return false, nil
		}
		if _, err := mpeg4audio.ParseADTS(head[:]); err != nil {
			return false, nil
		}
	}
	return true, nil
}

func errorf(format string, args ...any) error {
	return fmt.Errorf("adts: "+format, args...)
}
