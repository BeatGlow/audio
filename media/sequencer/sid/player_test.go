package sid

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
)

func TestNTSCHeaderClocksTheMachine(t *testing.T) {
	data, err := os.ReadFile("testdata/Advanced.sid")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		flags uint16
		want  uint64
	}{{0x14, c64.ClockPAL}, {0x18, c64.ClockNTSC}, {0x10, c64.ClockPAL}, {0x1c, c64.ClockPAL}} {
		d := bytes.Clone(data)
		binary.BigEndian.PutUint16(d[0x76:], tc.flags)
		m, err := Load(bytes.NewReader(d))
		if err != nil {
			t.Fatal(err)
		}
		p, err := newPlayer(m, 48000, nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.clock != tc.want || p.m.Clock() != tc.want {
			t.Errorf("flags %#x: clock %d, machine %d, want %d", tc.flags, p.clock, p.m.Clock(), tc.want)
		}
	}
}

// TestFastForwardStrategiesAgree seeks with each strategy and expects the
// same samples afterwards: the strategies differ in speed only.
func TestFastForwardStrategiesAgree(t *testing.T) {
	for _, name := range []string{"Advanced", "Ninjackie", "Maduplec3"} {
		data, err := os.ReadFile("testdata/" + name + ".sid")
		if err != nil {
			t.Fatal(err)
		}
		var results [][]int32
		for _, mode := range []int{ffAuto, ffLazy, ffBulk} {
			m, err := Load(bytes.NewReader(data), WithSongLengths(nil))
			if err != nil {
				t.Fatal(err)
			}
			s, err := newSource(t.Context(), m, 32000)
			if err != nil {
				t.Fatal(err)
			}
			s.p.ffMode = mode
			if err := s.SeekFrame(32000 * 8); err != nil {
				t.Fatal(err)
			}
			buf := audio.NewBuffer[int32](2, 8000)
			if _, err := s.ReadFrames(buf); err != nil {
				t.Fatal(err)
			}
			results = append(results, buf[0])
		}
		for i := 1; i < len(results); i++ {
			for j := range results[0] {
				if results[i][j] != results[0][j] {
					t.Fatalf("%s: strategy %d differs from auto at frame %d: %d vs %d", name, i, j, results[i][j], results[0][j])
				}
			}
		}
	}
}

// An init that returns after three seconds is not cut short: play starts
// once it is done. Julian Jaymz builds tables in init for up to 3.3 s
// (Square_Two), and its play reads them.
func TestLongInitFinishesBeforePlay(t *testing.T) {
	const flag = 0xfb
	init := []byte{
		0xa9, 9, 0x85, 0xfc, // LDA #9; STA $FC: passes of about 0.35 s
		0xa2, 0x00, 0xa0, 0x00, // pass: LDX #0; LDY #0
		0x88, 0xd0, 0xfd, // DEY; BNE
		0xca, 0xd0, 0xf8, // DEX; BNE
		0xc6, 0xfc, 0xd0, 0xf2, // DEC $FC; BNE pass
		0xa9, 0x01, 0x85, flag, // LDA #1; STA flag
		0x60, // RTS
	}
	play := []byte{0xa5, flag, 0xd0, 0x01, 0x02, 0x60} // LDA flag; BNE +1; JAM; RTS
	body := make([]byte, 0x200)
	copy(body, init)
	copy(body[0x100:], play)
	hdr := make([]byte, 0x7c)
	copy(hdr, "PSID")
	binary.BigEndian.PutUint16(hdr[4:], 2)
	binary.BigEndian.PutUint16(hdr[6:], 0x7c)
	binary.BigEndian.PutUint16(hdr[0x0a:], 0x1000)
	binary.BigEndian.PutUint16(hdr[0x0c:], 0x1100)
	binary.BigEndian.PutUint16(hdr[0x0e:], 1)
	binary.BigEndian.PutUint16(hdr[0x10:], 1)
	binary.BigEndian.PutUint16(hdr[0x76:], 0x14)
	data := append(append(hdr, 0x00, 0x10), body...)
	m, err := Load(bytes.NewReader(data), WithSongLengths(nil))
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPlayer(m, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	cpu := p.m.CPU()
	for p.now < p.origin+5*p.clock && !cpu.Jammed {
		p.advance()
	}
	if cpu.Jammed {
		t.Fatalf("play ran before init returned: CPU jammed at $%04X", cpu.PC)
	}
	if p.m.RAM()[flag] != 1 {
		t.Fatal("init did not finish")
	}
}
