package mod_test

import (
	"encoding/binary"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func TestParseLongProTrackerModuleFindsSamplesAfterStoredPatterns(t *testing.T) {
	const headerSize = 1084
	const patternSize = 64 * 4 * 4
	const storedPatterns = 66
	sampleData := []byte{0, 0, 64, 192, 127, 128}
	data := make([]byte, headerSize+storedPatterns*patternSize+len(sampleData))
	copy(data[1080:headerSize], "M!K!")
	data[950], data[951] = 1, 127
	data[952], data[953] = 64, 65 // The second order is unused, but its pattern is stored.
	binary.BigEndian.PutUint16(data[42:44], uint16(len(sampleData)/2))
	data[45] = 64
	copy(data[headerSize+64*patternSize:], []byte{0x01, 0xac, 0x10, 0x00})
	copy(data[headerSize+storedPatterns*patternSize:], sampleData)

	module, err := mod.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(module.Patterns) != storedPatterns || module.Orders[0] != 64 || module.SongLength != 1 {
		t.Fatalf("got %d patterns, %d orders, first order %d", len(module.Patterns), module.SongLength, module.Orders[0])
	}
	if note := module.Patterns[64][0][0]; note.Period != 428 || note.Sample != 1 {
		t.Fatalf("playing order lost its note: %+v", note)
	}
	got := module.Samples[0].PCM[0]
	if got[2] != 0.5 || got[3] != -0.5 || got[5] != -1 {
		t.Fatalf("sample did not start after the stored patterns: %v", got)
	}
}
