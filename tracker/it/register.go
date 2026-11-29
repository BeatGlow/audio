package it

import (
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("IT", 4, func(p []byte) bool {
		return len(p) >= 4 && string(p[:4]) == "IMPM"
	}, 4, 30, Load, NewReplay[int32])
}
