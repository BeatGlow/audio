package mod

import (
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
)

// Name is the sequencer name.
const Name = "MOD"

// Sequencer reads MOD modules.
var Sequencer = sequencer.New(Name, []string{".mod"}, probeSize, probe, Load, newRegisteredReplay, (*Module).Metadata)

func init() { media.RegisterSequencer(Sequencer) }
