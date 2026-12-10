package sid

import (
	"fmt"
	"testing"
)

// TestAmpDependence prints the band shape of the reference at several input
// levels, relative to the lowest band, to expose level dependent cutoff.
func TestAmpDependence(t *testing.T) {
	fitEnabled(t)
	for _, m := range []Model{Model6581, Model8580} {
		for _, mode := range []int{1, 4} {
			for _, fc := range []int{0x200, 0x500} {
				var prev []float64
				for _, env := range []int{15, 8, 3} {
					s := newSpec("", sweepLog(0x81, 0xffff, 1, mode, fc, 0, 15, env))
					d := s.bands(refRun(t, m, true, s.log, s.total))
					line := fmt.Sprintf("%v mode%d fc%03x env%2d:", m, mode, fc, env)
					for i := 3; i < len(d); i++ {
						if prev == nil {
							line += fmt.Sprintf(" %5.1f", d[i]-d[3])
						} else {
							line += fmt.Sprintf(" %+5.1f", (d[i]-d[3])-(prev[i]-prev[3]))
						}
					}
					if prev == nil {
						prev = d
					}
					t.Log(line)
				}
			}
		}
	}
}
