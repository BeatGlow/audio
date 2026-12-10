package wave

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the registered container name.
const Name = "wave"

// Signature selects the file signature and size fields a muxer writes.
type Signature string

const (
	Auto Signature = ""     // Use RIFF when it fits and RF64 otherwise.
	RIFF Signature = "RIFF" // Use 32-bit chunk sizes.
	RF64 Signature = "RF64" // Always use RF64 with 64-bit sizes.
	BW64 Signature = "BW64" // Always use BW64 with 64-bit sizes.
)

// Container reads and writes WAVE. The zero value reads every WAVE variant
// and writes Auto.
type Container struct {
	// Signature selects the file signature when writing.
	Signature Signature

	// ContainerBits restricts the integer or float storage width when
	// writing. Zero accepts every width. CodecFor chooses the narrowest
	// codec for it.
	ContainerBits int
}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	for _, s := range specs {
		media.RegisterMapping(mapping{spec: s})
	}
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (c Container) Extensions() []string {
	switch c.Signature {
	case RF64:
		return []string{".wav", ".wave", ".rf64"}
	case BW64:
		return []string{".wav", ".wave", ".bw64"}
	}
	return []string{".wav", ".wave"}
}

// Accepts implements media.MuxContainer. A nonzero ContainerBits accepts
// only the PCM codecs of that width.
func (c Container) Accepts(id media.CodecID) bool {
	s, ok := specFor(id)
	if !ok {
		return false
	}
	if c.ContainerBits == 0 || s.compand() {
		return true
	}
	return s.bits == c.ContainerBits
}

// CodecFor returns the PCM codec that stores an input encoding the way the
// WAVE encoder of audio does. Without ContainerBits it picks the narrowest
// width that holds the valid bits, at least 16 for signed samples. Use alaw
// or mulaw directly for G.711.
func (c Container) CodecFor(e audio.Encoding) (media.CodecID, error) {
	bits := c.ContainerBits
	if e.Kind == audio.FloatPCM {
		if bits == 0 {
			bits = e.Bits
		}
		if bits == e.Bits {
			switch bits {
			case 32:
				return "pcm-f32le", nil
			case 64:
				return "pcm-f64le", nil
			}
		}
		return "", errorf("%w: float storage must match 32- or 64-bit input", audio.ErrFormat)
	}
	if bits == 0 {
		bits = (e.Bits + 7) &^ 7
		if e.Kind == audio.SignedPCM {
			bits = max(bits, 16)
		}
	}
	if e.Bits > 0 && e.Bits <= bits {
		switch {
		case e.Kind == audio.UnsignedPCM && bits == 8:
			return "pcm-u8", nil
		case e.Kind == audio.SignedPCM && bits == 16:
			return "pcm-s16le", nil
		case e.Kind == audio.SignedPCM && bits == 24:
			return "pcm-s24le", nil
		case e.Kind == audio.SignedPCM && bits == 32:
			return "pcm-s32le", nil
		}
	}
	return "", errorf("%w: needs unsigned 8-bit or signed 16-, 24-, or 32-bit storage with enough valid bits", audio.ErrFormat)
}
