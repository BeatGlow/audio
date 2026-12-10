package mp4

import (
	"context"
	"encoding/binary"
	"io"
	"slices"

	"github.com/BeatGlow/audio/media"
)

// Name is the container name.
const Name = "mp4"

// Codec IDs of the supported streams, by the IDs the codec packages register.
const (
	CodecAAC  media.CodecID = "aac"
	CodecALAC media.CodecID = "alac"
	CodecOpus media.CodecID = "opus"
	CodecFLAC media.CodecID = "flac"
	CodecDTS  media.CodecID = "dts"
)

// Native stream IDs, the sample entry types.
const (
	NativeAAC  = "mp4a"
	NativeALAC = "alac"
	NativeOpus = "Opus"
	NativeFLAC = "fLaC"
	NativeDTSC = "dtsc"
	NativeDTSH = "dtsh"
	NativeDTSL = "dtsl"
	NativeDTSE = "dtse"
)

// Container reads and writes MP4.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(aacMapping{})
	media.RegisterMapping(alacMapping{})
	media.RegisterMapping(opusMapping{})
	media.RegisterMapping(flacMapping{})
	media.RegisterMapping(dtsMapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".m4a", ".mp4", ".m4b"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool {
	return id == CodecAAC || id == CodecALAC || id == CodecFLAC
}

// firstBoxes are the box types a file can start with.
var firstBoxes = [...]string{"ftyp", "moov", "mdat", "free", "skip", "wide", "pdin", "uuid"}

// imageBrands are the major brands of image files, which share the file type
// box with MP4 and hold no audio.
var imageBrands = [...]string{"heic", "heix", "hevc", "hevx", "mif1", "msf1", "avif", "avis"}

// Probe implements media.DemuxContainer. It accepts a first box of a type a
// movie file starts with and a plausible size, and for a file type box
// rejects the brands of image files.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [16]byte
	n, _ := r.ReadAt(head[:], 0)
	if n < 8 || size < 8 {
		return false, nil
	}
	if !slices.Contains(firstBoxes[:], string(head[4:8])) {
		return false, nil
	}
	total := int64(binary.BigEndian.Uint32(head[:4]))
	switch total {
	case 0:
		total = size
	case 1:
		if n < 16 {
			return false, nil
		}
		total = int64(binary.BigEndian.Uint64(head[8:]))
	}
	// A box can run past the input, as in a truncated file. Opening reports
	// the truncation.
	if total < 8 {
		return false, nil
	}
	if string(head[4:8]) == "ftyp" {
		if total < 16 || n < 12 {
			return false, nil
		}
		return !slices.Contains(imageBrands[:], string(head[8:12])), nil
	}
	return true, nil
}
