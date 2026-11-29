package xm

import (
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("XM", 17, func(p []byte) bool {
		return len(p) >= 17 && string(p[:17]) == "Extended Module: "
	}, 17, 37, Load, NewReplay[int32])
}
