package midi_test

import (
	"bytes"
	"fmt"
	"os"

	"github.com/BeatGlow/audio/synth/midi"
)

// Read a Standard MIDI File and schedule its messages to frames at 48 kHz.
func ExampleFile_Schedule() {
	data, err := os.ReadFile("../../testdata/midi/scale-format0.mid")
	if err != nil {
		panic(err)
	}
	f, err := midi.ReadFile(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	msgs, end, err := f.Schedule(48000)
	if err != nil {
		panic(err)
	}
	for _, m := range msgs[:5] {
		fmt.Printf("frame %d: % X\n", m.Frame, m.Message.Append(nil))
	}
	fmt.Println("end frame", end)
	// Output:
	// frame 0: C0 00
	// frame 0: 90 3C 64
	// frame 20000: 80 3C 40
	// frame 24000: 90 3E 64
	// frame 44000: 80 3E 40
	// end frame 192000
}

// Split a MIDI byte stream into messages; the second note on uses running
// status.
func ExampleParser() {
	var p midi.Parser
	p.Parse([]byte{0x90, 60, 100, 64, 100, 0xF8}, func(in midi.Input) bool {
		fmt.Printf("% X\n", in.Message.Append(nil))
		return true
	})
	// Output:
	// 90 3C 64
	// 90 40 64
	// F8
}
