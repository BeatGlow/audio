package latm

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/aac"
)

// Name is the registered container name.
const Name = "loas"

// CodecAAC is the codec of the access units. It is the codec of the ADTS
// container.
const CodecAAC = aac.CodecAAC

// probeLimit bounds the bytes Probe reads.
const probeLimit = 64 << 10

// Container reads LOAS streams.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".loas", ".latm"} }

// Probe implements media.DemuxContainer. It accepts a sync word at the start
// with a nonzero audioMuxLengthBytes, followed by a second sync word where the
// frame ends, or by the end of the input. It reads at most 64 KiB.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	if size < headerSize {
		return false, nil
	}
	var head [headerSize]byte
	if _, err := r.ReadAt(head[:], 0); err != nil || !isSync(head[:]) {
		return false, nil
	}
	end := int64(headerSize) + int64(head[1]&0x1f)<<8 + int64(head[2])
	if end == headerSize || end > size || end > probeLimit {
		return false, nil
	}
	if end == size {
		return true, nil
	}
	var next [2]byte
	if end+2 > size {
		return false, nil
	}
	if _, err := r.ReadAt(next[:], end); err != nil {
		return false, nil
	}
	return isSync(next[:]), nil
}

// isSync reports whether p starts with the 11-bit syncword 0x2B7.
func isSync(p []byte) bool { return p[0] == syncByte && p[1]&0xe0 == 0xe0 }

func errorf(format string, args ...any) error {
	return fmt.Errorf("loas: "+format, args...)
}
