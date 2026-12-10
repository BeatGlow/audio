package midi_test

import (
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/midi"
	"github.com/BeatGlow/audio/synth/sf2"
)

// risingFrequency estimates the frequency of a steady tone from the spacing
// of its rising zero crossings.
func risingFrequency(samples []int32, rate int) float64 {
	var first, last float64
	crossings := 0
	for i := 1; i < len(samples); i++ {
		if samples[i-1] >= 0 || samples[i] < 0 {
			continue
		}
		// Interpolate the crossing between the two samples.
		at := float64(i-1) + float64(-samples[i-1])/float64(samples[i]-samples[i-1])
		if crossings == 0 {
			first = at
		}
		last = at
		crossings++
	}
	if crossings < 2 {
		return 0
	}
	return float64(crossings-1) / (last - first) * float64(rate)
}

func TestReplayWithSoundFontBankPlaysKeyPitch(t *testing.T) {
	const rate = 48000
	in, err := os.Open("../../../testdata/midi/scale-format0.mid")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	m, err := midi.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	bankFile, err := os.Open("../../../testdata/sf2/tones.sf2")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bankFile.Close() }()
	bank, err := sf2.Load(bankFile)
	if err != nil {
		t.Fatal(err)
	}
	r, err := midi.NewReplay[int32](m, rate, midi.WithBank(bank))
	if err != nil {
		t.Fatal(err)
	}
	out := readAll(t, r, 4096)

	// The first note is key 60 for 20000 frames. Skip the attack and stop
	// before the release.
	note := out[0][rate/20 : rate*3/10]
	var peak int32
	for _, v := range note {
		peak = max(peak, v, -v)
	}
	if peak < 100 {
		t.Fatalf("first note is silent, peak %d", peak)
	}
	want := 440 * math.Pow(2, (60-69)/12.0)
	if got := risingFrequency(note, rate); math.Abs(got-want) > 1 {
		t.Errorf("first note = %.2f Hz, want %.2f Hz (key 60)", got, want)
	}
}
