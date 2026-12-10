package midi_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/midi"
)

// list returns a RIFF LIST chunk of the given type.
func list(typ string, parts ...[]byte) []byte {
	return chunk("LIST", append([]byte(typ), bytes.Join(parts, nil)...))
}

func le(vs ...any) []byte {
	var b bytes.Buffer
	for _, v := range vs {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	return b.Bytes()
}

// buildSineDLS returns a DLS Level 1 collection with one melodic instrument,
// bank 0 program 0, that loops one 100-sample cycle of a sine at 44.1 kHz,
// a 441 Hz tone, with unity note 69.
func buildSineDLS() []byte {
	pcm := make([]int16, 100)
	for i := range pcm {
		pcm[i] = int16(math.Round(16000 * math.Sin(2*math.Pi*float64(i)/100)))
	}
	wsmp := le(uint32(20), uint16(69), int16(0), int32(0), uint32(0), uint32(1),
		uint32(16), uint32(0), uint32(0), uint32(len(pcm)))
	wave := list("wave",
		chunk("fmt ", le(uint16(1), uint16(1), uint32(44100), uint32(88200), uint16(2), uint16(16))),
		chunk("data", le(pcm)))
	rgn := list("rgn ",
		chunk("rgnh", le(uint16(0), uint16(127), uint16(0), uint16(127), uint16(0), uint16(0))),
		chunk("wsmp", wsmp),
		chunk("wlnk", le(uint16(0), uint16(0), uint32(1), uint32(0))))
	ins := list("ins ",
		chunk("insh", le(uint32(1), uint32(0), uint32(0))),
		list("lrgn", rgn))
	body := append([]byte("DLS "), chunk("colh", le(uint32(1)))...)
	body = append(body, list("lins", ins)...)
	body = append(body, list("wvpl", wave)...)
	return chunk("RIFF", body)
}

func TestRMIPlaysEmbeddedDLS(t *testing.T) {
	const rate = 48000
	// One second of key 69 on channel 0.
	trk := []byte{0x00, 0x90, 69, 100, 0x87, 0x40, 0x80, 69, 0, 0x00, 0xFF, 0x2F, 0x00}
	smf := append([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00"), byte(len(trk)))
	smf = append(smf, trk...)
	render := func(dls []byte) []int32 {
		m, err := midi.Load(bytes.NewReader(buildRMI(smf, nil, dls)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := midi.NewReplay[int32](m, rate)
		if err != nil {
			t.Fatal(err)
		}
		return readAll(t, r, 4096)[0]
	}
	out := render(buildSineDLS())
	// Count zero crossings over 0.1 to 0.5 s: a 441 Hz sine gives 2 per cycle.
	seg := out[rate/10 : rate/2]
	crossings := 0
	for i := 1; i < len(seg); i++ {
		if (seg[i] >= 0) != (seg[i-1] >= 0) {
			crossings++
		}
	}
	hz := float64(crossings) / 2 / 0.4
	if math.Abs(hz-441) > 3 {
		t.Fatalf("embedded DLS note measured %.1f Hz, want 441 Hz from the DLS sine", hz)
	}
	if def := render(nil); len(def) >= rate/2 && slicesEqual(def[rate/10:rate/2], seg) {
		t.Fatal("embedded DLS rendered the same as the built-in bank")
	}
}

// A program the embedded DLS lacks plays from the built-in bank, as
// DirectMusic layers an RMI's instruments over General MIDI.
func TestRMIEmbeddedDLSFallsBackForOtherPrograms(t *testing.T) {
	const rate = 48000
	// Program 40 (violin), then one second of key 69 on channel 0.
	trk := []byte{0x00, 0xC0, 40, 0x00, 0x90, 69, 100, 0x87, 0x40, 0x80, 69, 0, 0x00, 0xFF, 0x2F, 0x00}
	smf := append([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00"), byte(len(trk)))
	smf = append(smf, trk...)
	render := func(dls []byte) []int32 {
		m, err := midi.Load(bytes.NewReader(buildRMI(smf, nil, dls)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := midi.NewReplay[int32](m, rate)
		if err != nil {
			t.Fatal(err)
		}
		return readAll(t, r, 4096)[0]
	}
	got, want := render(buildSineDLS()), render(nil)
	loud := false
	for _, v := range want[:rate/2] {
		loud = loud || v != 0
	}
	if !loud || !slicesEqual(got, want) {
		t.Fatalf("program 40 with an embedded program 0 DLS differs from the built-in bank (loud %v)", loud)
	}
}

func slicesEqual(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
