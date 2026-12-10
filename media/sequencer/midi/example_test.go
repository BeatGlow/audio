package midi_test

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/midi"
)

// Load a Standard MIDI File and render it with the built-in bank.
func ExampleLoad() {
	f, err := os.Open("../../../testdata/midi/scale-format0.mid")
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	m, err := midi.Load(f, midi.WithTail(time.Second))
	if err != nil {
		panic(err)
	}
	src, err := m.NewSource(context.Background(), 48000)
	if err != nil {
		panic(err)
	}
	format := src.PCMFormat()
	fmt.Println(m.Metadata().Title(), format.RateHz, len(format.Layout))
	// Output: C major scale 48000 2
}
