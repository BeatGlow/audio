//go:build sidstats

package sid

import (
	"fmt"
	"io"
)

// Horizon reasons, counted by the sidstats build only.
const (
	hrNoiseCombined = iota
	hrRelShift
	hrTestNoiseFill
	hrRegistered
	hrSyncRose
	hrMSBPending
	hrEnvPending
	hrEnvSkip
	hrSyncCross
	hrMSBCross
	hrNone
	hrCount
)

var hrNames = [hrCount]string{"noise-combined", "relshift", "test-noise-fill", "registered-path",
	"sync-rose", "msb-pending", "env-pending", "env-skip", "sync-cross", "msb-cross", "none"}

var (
	statCuts  [hrCount]uint64
	statSteps uint64
	statBulks uint64
	statBulkC uint64
	statWhy   int
)

// statCut counts a horizon that ends a bulk run for the given reason.
func statCut(r int) { statWhy = r }

// statCount counts the last horizon as a cut.
func statCount() { statCuts[statWhy]++ }

func statStep() { statSteps++ }

func statBulk(k uint64) { statBulks++; statBulkC += k }

// StatsReset clears the counters.
func StatsReset() {
	statCuts, statSteps, statBulks, statBulkC = [hrCount]uint64{}, 0, 0, 0
}

// StatsDump writes the counters.
func StatsDump(w io.Writer) {
	fmt.Fprintf(w, "full steps %d, bulk runs %d, bulk cycles %d\n", statSteps, statBulks, statBulkC)
	for i, n := range statCuts {
		fmt.Fprintf(w, "  horizon %-16s %d\n", hrNames[i], n)
	}
}
