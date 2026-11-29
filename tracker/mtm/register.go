package mtm

import (
	"errors"

	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("MTM", 3, func(p []byte) bool {
		return len(p) >= 3 && string(p[:3]) == "MTM"
	}, 4, 24, Load, registeredReplay)
}

func registeredReplay(m *Module) (*Replay[int32], tracker.ReplayConfig[int32], error) {
	replay, config, err := NewReplay[int32](m, RenaissanceGUS)
	if errors.Is(err, ErrRenaissanceRows) {
		return NewReplay[int32](m, OpenMPT)
	}
	return replay, config, err
}
