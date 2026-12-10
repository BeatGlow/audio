package c64

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

// outSID drives a chip through its sample output: every access first clocks
// the chip up to the cycle of the access, one sample per cycle.
type outSID struct {
	chip *sid.Chip
	buf  []int32
}

func (o *outSID) catchUp(cycle uint64) {
	for n := cycle - o.chip.Cycle(); n > 0 && cycle > o.chip.Cycle(); n = cycle - o.chip.Cycle() {
		o.chip.Output(o.buf[:min(n, uint64(len(o.buf)))])
	}
}

func (o *outSID) Read(reg byte, cycle uint64) byte {
	o.catchUp(cycle)
	return o.chip.Read(reg, cycle)
}

func (o *outSID) Write(reg, v byte, cycle uint64) {
	o.catchUp(cycle)
	o.chip.Write(reg, v, cycle)
}

// BenchmarkTune plays init and 3 minutes of each tune through the C64
// machine into the chip's sample output. The "linear" variant mixes with
// the digital mixer, "analog" with the analog stage. The speed metric is
// seconds of playback per second of CPU time. Run it with -benchtime 1x.
func BenchmarkTune(b *testing.B) {
	const seconds = 180
	for _, mix := range []string{"linear", "analog"} {
		for _, tn := range loadTunes(b) {
			b.Run(mix+"/"+tn.name, func(b *testing.B) {
				for b.Loop() {
					chip := sid.New(sid.Model6581)
					if mix == "analog" {
						chip.SetMixer(sid.NewAnalogMixer(sid.Model6581))
					}
					o := &outSID{chip: chip, buf: make([]int32, 4096)}
					m := setupMode(b, tn, o, modeCIA)
					c := m.CPU()
					m.Run(c.Cycles + seconds*ClockPAL)
					o.catchUp(c.Cycles)
				}
				b.ReportMetric(float64(seconds*b.N)/b.Elapsed().Seconds(), "x-realtime")
			})
		}
	}
}
