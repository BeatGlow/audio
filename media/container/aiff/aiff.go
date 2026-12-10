package aiff

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Container and codec names.
const (
	Name         = "aiff"      // Reads AIFF and AIFF-C, writes AIFF.
	NameAIFC     = "aifc"      // Writes AIFF-C.
	NameAIFCTwos = "aifc-twos" // Writes AIFF-C with the twos code.
)

// Codec IDs the container maps, as plain strings so that no codec package
// is imported.
const (
	pcmS8BE  media.CodecID = "pcm-s8"
	pcmS16BE media.CodecID = "pcm-s16be"
	pcmS24BE media.CodecID = "pcm-s24be"
	pcmS32BE media.CodecID = "pcm-s32be"
	pcmS16LE media.CodecID = "pcm-s16le"
	pcmS24LE media.CodecID = "pcm-s24le"
	pcmS32LE media.CodecID = "pcm-s32le"
	pcmF32BE media.CodecID = "pcm-f32be"
	pcmF64BE media.CodecID = "pcm-f64be"
	alaw     media.CodecID = "alaw"
	mulaw    media.CodecID = "mulaw"
	ima4     media.CodecID = "ima4"
)

// Profile is a muxing container for one AIFF or AIFF-C profile.
type Profile struct {
	name       string
	extensions []string
	aifc       bool
	twos       bool
}

// Container reads AIFF and AIFF-C and writes AIFF. Write AIFF-C with AIFC or
// AIFCTwos.
type Container struct{}

// aiffProfile is the muxing profile of Container.
var aiffProfile = &Profile{name: Name, extensions: []string{".aif", ".aiff"}}

var (
	// AIFC is the muxing container for AIFF-C.
	AIFC = &Profile{name: NameAIFC, extensions: []string{".aifc"}, aifc: true}
	// AIFCTwos is the muxing container for AIFF-C with the twos code.
	AIFCTwos = &Profile{name: NameAIFCTwos, extensions: []string{".aifc"}, aifc: true, twos: true}
)

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
	_ media.MuxContainer   = (*Profile)(nil)
)

// Name implements media.Container.
func (Container) Name() string { return aiffProfile.Name() }

// Extensions implements media.Container.
func (Container) Extensions() []string { return aiffProfile.Extensions() }

// Accepts reports whether Container writes the codec.
func (Container) Accepts(id media.CodecID) bool { return aiffProfile.Accepts(id) }

// NewMuxer implements media.MuxContainer.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	return aiffProfile.NewMuxer(ctx, w, o)
}

func init() {
	media.RegisterContainer(Container{})
	media.RegisterContainer(AIFC)
	media.RegisterContainer(AIFCTwos)
	// The reading container maps everything the files can hold, including
	// what plain AIFF cannot write, because Identify serves both forms.
	// Describe still checks the profile, so the writing containers and the
	// "aiff" mappings agree on what each one writes.
	for _, id := range readable {
		media.RegisterMapping(mapping{container: Name, codec: id})
	}
	for _, p := range []*Profile{AIFC, AIFCTwos} {
		for _, id := range p.codecs() {
			media.RegisterMapping(mapping{container: p.name, codec: id})
		}
	}
}

// readable lists every codec ID a file can hold. Little-endian PCM wider
// than 16 bits can be read, but not written.
var readable = []media.CodecID{pcmS8BE, pcmS16BE, pcmS24BE, pcmS32BE, pcmS16LE, pcmS24LE, pcmS32LE,
	pcmF32BE, pcmF64BE, alaw, mulaw, ima4}

// Name implements media.Container.
func (p *Profile) Name() string { return p.name }

// Extensions implements media.Container. Reading ignores extensions.
func (p *Profile) Extensions() []string { return append([]string(nil), p.extensions...) }

// codecs lists the codec IDs the profile can write.
func (p *Profile) codecs() []media.CodecID {
	switch {
	case p.twos:
		return []media.CodecID{pcmS16BE}
	case p.aifc:
		return []media.CodecID{pcmS8BE, pcmS16BE, pcmS24BE, pcmS32BE, pcmS16LE,
			pcmF32BE, pcmF64BE, alaw, mulaw, ima4}
	}
	return []media.CodecID{pcmS8BE, pcmS16BE, pcmS24BE, pcmS32BE}
}

// Accepts implements media.MuxContainer.
func (p *Profile) Accepts(id media.CodecID) bool {
	for _, c := range p.codecs() {
		if c == id {
			return true
		}
	}
	return false
}
