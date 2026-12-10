package mp3

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the registered container name.
const Name = "mp3"

// CodecMP3 is the ID of the codec the container holds.
const CodecMP3 media.CodecID = "mp3"

// Container reads and writes MP3 files.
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
func (Container) Extensions() []string { return []string{".mp3"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool { return id == CodecMP3 }

// Probe implements media.DemuxContainer. It accepts input that starts with a
// Layer III frame that a second frame, or a free-format frame size,
// confirms. A tag in front of the frame is the job of the container id3.
func (Container) Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error) {
	rate, err := mp3.Probe(r, size, 0)
	if cancelled := ctx.Err(); cancelled != nil {
		return false, cancelled
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false, err
	}
	return rate != 0, nil
}
