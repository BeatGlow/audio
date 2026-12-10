//go:build !sidstats

package sid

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

func statCut(int)       {}
func statCount()        {}
func statStep()         {}
func statBulk(k uint64) {}
