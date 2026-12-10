package media

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// Sequencer loads a module format. Modules are rendered, not decoded.
type Sequencer interface {
	Name() string
	Extensions() []string
	Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error)
	// Load reads a module. A sequencer without tracks returns
	// ErrTrackSelectionUnsupported when o selects a track.
	Load(ctx context.Context, r io.Reader, o LoadOptions) (Module, error)
}

// LoadOptions configures Sequencer.Load, like DemuxOptions does for a
// container.
type LoadOptions struct {
	// Track selects a track, such as a subtune, when TrackSelected is set.
	Track         int
	TrackSelected bool
}

// Module is a loaded tracker module.
type Module interface {
	Metadata() tag.Metadata

	// NewSource renders stereo signed PCM in int32 at rateHz, or 48 kHz
	// when zero, at the depth its PCMFormat reports. The source may
	// implement audio.FrameSeeker.
	NewSource(ctx context.Context, rateHz int) (audio.Source[int32], error)
}

// FloatModule is a [Module] that renders in floating point. A reader takes
// its float source instead of NewSource, so that the samples are rounded
// once, to the depth the reader delivers, and float output keeps values
// beyond full scale.
type FloatModule interface {
	Module

	// NewFloatSource renders stereo 32-bit float PCM at rateHz, or 48 kHz
	// when zero. Full scale is 1.0. output is the encoding the caller stores
	// the samples in, or zero when unknown; a renderer that ends on silence
	// measures it against one least significant bit of output. The source
	// may implement audio.FrameSeeker.
	NewFloatSource(ctx context.Context, rateHz int, output audio.Encoding) (audio.Source[float32], error)
}
