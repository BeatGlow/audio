package stm

import (
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("STM", 32, func(p []byte) bool {
		return len(p) >= 32 && isRegisteredSTM(p)
	}, 0, 20, Load, NewReplay[int32])
}

func isRegisteredSTM(header []byte) bool {
	if len(header) < 32 || header[28] != 26 && header[28] != 2 || header[29] != 2 || header[30] != 2 {
		return false
	}
	for _, b := range header[20:28] {
		if b < 32 || b >= 127 {
			return false
		}
	}
	return true
}
