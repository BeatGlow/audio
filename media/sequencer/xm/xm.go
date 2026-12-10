package xm

import (
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
)

// Name is the sequencer name.
const Name = "XM"

// Sequencer reads XM modules.
var Sequencer = sequencer.New(Name, []string{".xm"}, probeSize, probe, Load, newRegisteredReplay, (*Module).Metadata)

func init() { media.RegisterSequencer(Sequencer) }

// newRegisteredReplay prepares the replay with the default options.
func newRegisteredReplay(m *Module) (*Replay[int32], sequencer.ReplayConfig[int32], error) {
	return NewReplay[int32](m)
}
