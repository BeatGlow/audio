package mtm

import (
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
)

// Name is the sequencer name.
const Name = "MTM"

// Sequencer reads MTM modules.
var Sequencer = sequencer.New(Name, []string{".mtm"}, probeSize, probe, Load, newRegisteredReplay, (*Module).Metadata)

func init() { media.RegisterSequencer(Sequencer) }
