package dts

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3"
)

// Name is the registered container name.
const Name = "dts"

// CodecDTS is the ID of the codec the stream holds.
const CodecDTS media.CodecID = "dts"

// Container reads DTS streams and DTS-HD files.
type Container struct{}

var _ media.DemuxContainer = Container{}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".dts", ".dtshd"} }

// hdMagic opens every DTS-HD file.
const hdMagic = "DTSHDHDR"

// probeSize is how much of the start Probe reads to check the first unit.
const probeSize = 64 << 10

// Probe implements media.DemuxContainer. It accepts the DTS-HD file magic,
// or a first access unit that frames cleanly and is followed by another
// sync word or the end of the input. A Core in a word packing the codec
// does not support is accepted too, so opening reports that.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	buf := make([]byte, probeSize)
	n, err := r.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, nil
	}
	buf = buf[:n]
	if len(buf) >= len(hdMagic) && string(buf[:len(hdMagic)]) == hdMagic {
		return true, nil
	}
	if len(buf) < 4 {
		return false, nil
	}
	atEOF := int64(n) >= size
	unit, _, err := dts.UnitSize(buf, atEOF)
	switch {
	case errors.Is(err, dts.ErrUnsupported):
		return true, nil
	case err != nil:
		return false, nil
	case unit == 0:
		// The first unit does not fit the probe window. The sync word and a
		// plausible size are enough.
		return isSync(buf), nil
	}
	if unit >= len(buf) {
		return true, nil // Truncated or ending the input: nothing more to check.
	}
	rest := buf[unit:]
	if len(rest) < 4 {
		return !atEOF, nil
	}
	return isSync(rest), nil
}

func isSync(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	switch binary.BigEndian.Uint32(b) {
	case 0x7ffe8001, 0x64582025, 0xfe7f0180, 0x1fffe800, 0xff1f00e8:
		return true
	}
	return false
}

// errorf wraps an error with the container name. The decoder's unsupported
// errors match media.ErrUnsupported.
func errorf(format string, args ...any) error {
	err := fmt.Errorf("dts: "+format, args...)
	if errors.Is(err, dts.ErrUnsupported) || errors.Is(err, media.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
