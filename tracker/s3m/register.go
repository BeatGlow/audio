package s3m

import (
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("S3M", 48, func(p []byte) bool {
		return len(p) >= 48 && string(p[44:48]) == "SCRM"
	}, 0, 28, Load, NewReplay[int32])
}
