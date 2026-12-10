package caf

import (
	"github.com/BeatGlow/audio/media"
)

// Name is the container name.
const Name = "caf"

// Codec IDs the container maps, as plain strings so that no codec package
// is imported.
const (
	alac     media.CodecID = "alac"
	alaw     media.CodecID = "alaw"
	mulaw    media.CodecID = "mulaw"
	ima4     media.CodecID = "ima4"
	pcmS8    media.CodecID = "pcm-s8"
	pcmS16LE media.CodecID = "pcm-s16le"
	pcmS16BE media.CodecID = "pcm-s16be"
	pcmS24LE media.CodecID = "pcm-s24le"
	pcmS24BE media.CodecID = "pcm-s24be"
	pcmS32LE media.CodecID = "pcm-s32le"
	pcmS32BE media.CodecID = "pcm-s32be"
	pcmF32LE media.CodecID = "pcm-f32le"
	pcmF32BE media.CodecID = "pcm-f32be"
	pcmF64LE media.CodecID = "pcm-f64le"
	pcmF64BE media.CodecID = "pcm-f64be"
)

// codecs lists every codec ID the container reads and writes.
var codecs = []media.CodecID{
	alac, alaw, mulaw, ima4,
	pcmS8, pcmS16LE, pcmS16BE, pcmS24LE, pcmS24BE, pcmS32LE, pcmS32BE,
	pcmF32LE, pcmF32BE, pcmF64LE, pcmF64BE,
}

// Container reads and writes CAF files.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	for _, id := range codecs {
		media.RegisterMapping(mapping{codec: id})
	}
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".caf"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool {
	for _, c := range codecs {
		if c == id {
			return true
		}
	}
	return false
}
