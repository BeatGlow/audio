package mod

import (
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("MOD", 1084, func(p []byte) bool {
		return len(p) >= 1084 && string(p[1080:]) == "M.K."
	}, 0, 20, Load, NewReplay[int32])
}
