//go:build !unix

package audio_test

import "time"

func processCPUTime() time.Duration { return 0 }
