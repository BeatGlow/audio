package s3m

import (
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
)

// Name is the sequencer name.
const Name = "S3M"

// Sequencer reads S3M modules.
var Sequencer = sequencer.New(Name, []string{".s3m"}, probeSize, probe, Load, newRegisteredReplay, (*Module).Metadata)

func init() { media.RegisterSequencer(Sequencer) }

// newRegisteredReplay prepares the replay with the default options.
func newRegisteredReplay(m *Module) (*Replay[int32], sequencer.ReplayConfig[int32], error) {
	return NewReplay[int32](m)
}
