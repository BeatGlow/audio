//go:build sidstats

package sid_test

import (
	"os"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/sid"
	chip "github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

// TestTuneStats renders 3 minutes of each tune and prints how often the
// chip ends a bulk run and why. Needs the sidstats build tag.
func TestTuneStats(t *testing.T) {
	const seconds, rate = 180, 48000
	for _, name := range tuneNames(t) {
		data := readTune(t, name)
		chip.StatsReset()
		buf := audio.NewBuffer[int32](2, 4800)
		src := source(t, data, rate, sid.WithDuration(time.Hour))
		for n := 0; n < seconds*rate; n += 4800 {
			if _, err := src.ReadFrames(buf); err != nil {
				t.Fatal(err)
			}
		}
		os.Stdout.WriteString("== " + name + "\n")
		chip.StatsDump(os.Stdout)
	}
}
