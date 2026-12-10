package ogg

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/media"
)

// Name is the container name, as the media registry knows it.
const Name = "ogg"

// Native stream names, as the mappings set Stream.NativeID.
const (
	NativeFLAC   = "FLAC"
	NativeOpus   = "Opus"
	NativeVorbis = "Vorbis"
)

// Codec IDs of the streams the container's mappings carry.
const (
	CodecFLAC   media.CodecID = "flac"
	CodecOpus   media.CodecID = "opus"
	CodecVorbis media.CodecID = "vorbis"
)

// Container reads and writes Ogg.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(flacMapping{})
	media.RegisterMapping(opusMapping{})
	media.RegisterMapping(vorbisMapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".ogg", ".oga", ".opus"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool {
	switch id {
	case CodecFLAC, CodecOpus, CodecVorbis:
		return true
	}
	return false
}

// Page header layout, from RFC 3533 section 6.
const (
	pageHeaderSize = 27
	maxLaces       = 255
	flagContinued  = 0x01
	flagBOS        = 0x02
)

// Probe implements media.DemuxContainer. It accepts a first page that opens a
// logical stream, with a valid header. A truncated first page still counts,
// and opening reports the truncation.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [pageHeaderSize + maxLaces]byte
	n, err := r.ReadAt(head[:min(size, int64(len(head)))], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if n == 0 || !bytes.HasPrefix([]byte(pageSignature), head[:min(n, len(pageSignature))]) ||
		n >= len(pageSignature) && string(head[:len(pageSignature)]) != pageSignature {
		return false, nil
	}
	if n < pageHeaderSize {
		return true, nil
	}
	if head[4] != 0 || head[5]&^byte(7) != 0 || head[5]&flagBOS == 0 || head[5]&flagContinued != 0 {
		return false, nil
	}
	return true, nil
}
