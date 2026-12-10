package stm

import (
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
)

// Name is the sequencer name.
const Name = "STM"

// Sequencer reads STM modules.
var Sequencer = sequencer.New(Name, []string{".stm"}, probeSize, probe, Load, newRegisteredReplay, (*Module).Metadata)

func init() { media.RegisterSequencer(Sequencer) }

// newRegisteredReplay prepares the replay with the default options.
func newRegisteredReplay(m *Module) (*Replay[int32], sequencer.ReplayConfig[int32], error) {
	return NewReplay[int32](m)
}
