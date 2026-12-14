//go:build unix

package audio_test

import (
	"syscall"
	"time"
)

// processCPUTime returns the user and system CPU time the process has used,
// which unlike wall time excludes the time the scheduler gave to others.
func processCPUTime() time.Duration {
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) != nil {
		return 0
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}
