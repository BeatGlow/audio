package dls

import (
	"bytes"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// TestControllerScaledLFODepth plays an LFO to pitch connection of 600
// cents with CC 1 as its control (4 Hz, a 1 kHz sine at its unity key).
// Tag W: the 20 ms zero-crossing frequency track
// swings 744 to 1299 Hz in Apple DLSMusicDevice (weight 2), 709 to 1371 Hz
// in FluidSynth and 726 to 1373 Hz in SpessaSynth (1 each) at CC 1 = 127,
// and stays at 1000 Hz in all three at CC 1 = 0.
func TestControllerScaledLFODepth(t *testing.T) {
	const rate = 48000
	pcm := make([]int16, rate)
	for i := range pcm {
		pcm[i] = int16(16000 * math.Sin(2*math.Pi*1000*float64(i)/rate))
	}
	var b bytes.Buffer
	b.Write(pcm16(pcm...))
	r := newRegion(0)
	r.conns = tc(
		c(srcNone, dstLFOFreq, sc(1200*math.Log2(4/absBase))),
		tConn{src: srcLFO, ctl: srcCC0 + 1, dst: dstPitch, scale: sc(600)},
	)
	d := tDLS{
		name:  "lfo",
		ins:   []tIns{{name: "lfo", regions: []tRegion{r}}},
		waves: []tWave{{name: "sine", rate: rate, data: b.Bytes(), wsmp: &tWsmp{unity: 60, loops: []tLoop{{0, 0, rate}}}}},
	}
	wt, _ := mustLoad(t, d)
	swing := func(cc1 uint8) (lo, hi float64) {
		s, err := synth.NewRenderer[float32](audio.Format{
			RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		}, wt)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range []midi.Message{
			midi.NewControlChange(0, 91, 0), midi.NewControlChange(0, 93, 0),
			midi.NewControlChange(0, 1, cc1), midi.NewNoteOn(0, 60, 100),
		} {
			if err := s.Schedule(0, m); err != nil {
				t.Fatal(err)
			}
		}
		buf := audio.NewBuffer[float32](2, 2*rate)
		if _, err := s.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		x := buf[0]
		lo, hi = math.Inf(1), 0
		for w := rate / 5; w+rate/50 <= len(x); w += rate / 50 {
			var z []int
			for i := w; i < w+rate/50-1; i++ {
				if x[i] < 0 && x[i+1] >= 0 {
					z = append(z, i)
				}
			}
			if len(z) > 2 {
				f := rate * float64(len(z)-1) / float64(z[len(z)-1]-z[0])
				lo, hi = math.Min(lo, f), math.Max(hi, f)
			}
		}
		return lo, hi
	}
	if lo, hi := swing(127); lo < 700 || lo > 760 || hi < 1290 || hi > 1400 {
		t.Errorf("CC 1 = 127: %.0f to %.0f Hz, references 709..744 to 1299..1373", lo, hi)
	}
	if lo, hi := swing(0); lo < 995 || hi > 1005 {
		t.Errorf("CC 1 = 0: %.0f to %.0f Hz, references 1000", lo, hi)
	}
}
