package psid

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fixtureDir holds the committed tunes used as real-world input.
const fixtureDir = "../../testdata"

// header builds a tune with the default header for magic and version, lets
// edit change it, and appends body.
func header(magic string, version uint16, edit func(h []byte), body ...byte) []byte {
	size := 0x7c
	if version == 1 {
		size = 0x76
	}
	h := make([]byte, size)
	copy(h, magic)
	binary.BigEndian.PutUint16(h[0x04:], version)
	binary.BigEndian.PutUint16(h[0x06:], uint16(size))
	binary.BigEndian.PutUint16(h[0x0a:], 0x1000) // init
	binary.BigEndian.PutUint16(h[0x0c:], 0x1003) // play
	binary.BigEndian.PutUint16(h[0x0e:], 1)      // songs
	binary.BigEndian.PutUint16(h[0x10:], 1)      // start song
	copy(h[0x16:], "Name")
	copy(h[0x36:], "Author")
	copy(h[0x56:], "Released")
	if edit != nil {
		edit(h)
	}
	return append(h, body...)
}

// data is a body with load address $1000 in its first two bytes.
var data = []byte{0x00, 0x10, 0x60, 0xea}

func mustParse(t *testing.T, b []byte) *File {
	t.Helper()
	f, err := Parse(b)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return f
}

func TestParseFixtures(t *testing.T) {
	// Values read from the header bytes with python3 -I, not from this package.
	tests := []struct {
		file     string
		version  uint16
		load     uint16
		init     uint16
		play     uint16
		songs    int
		start    int
		speed    uint32
		name     string
		author   string
		released string
		clock    Clock
		model    SIDModel
		startPg  uint8
		pageLen  uint8
	}{
		{"Advanced.sid", 2, 0x1000, 0x1000, 0x1003, 1, 1, 0x00000000, "Advanced", "Thomas Mogensen (DRAX)", "1993 Vibrants", ClockPAL, SIDModel6581, 0, 0},
		{"Brubaker_intro.sid", 2, 0x1000, 0x1000, 0x1021, 1, 1, 0x00000001, "Brubaker (intro)", "Jens-Christian Huus", "1992 Golden Disk 64/CP Verlag", ClockPAL, SIDModel6581, 0, 0},
		{"Guldkornekspressen_Jingles.sid", 2, 0x1000, 0x1000, 0x1003, 9, 1, 0x00000000, "Guldkornekspressen Jingles", "Jens-Christian Huus", "1991 Silverrock", ClockPAL, SIDModel6581, 0, 0},
		{"Maduplec3.sid", 2, 0x0f00, 0x1000, 0x1021, 2, 2, 0x00000003, "Maduplec3", "Jens-Christian Huus", "1991 Vibrants", ClockPAL, SIDModel6581, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(fixtureDir, tc.file))
			if err != nil {
				t.Skipf("fixture missing: %v", err)
			}
			f := mustParse(t, raw)
			if f.RSID || f.Version != tc.version {
				t.Errorf("RSID=%v Version=%d, want PSID version %d", f.RSID, f.Version, tc.version)
			}
			if !f.LoadInData || f.LoadAddress != tc.load {
				t.Errorf("load = $%04X (in data %v), want $%04X from data", f.LoadAddress, f.LoadInData, tc.load)
			}
			if f.InitAddress != tc.init || f.PlayAddress != tc.play {
				t.Errorf("init/play = $%04X/$%04X, want $%04X/$%04X", f.InitAddress, f.PlayAddress, tc.init, tc.play)
			}
			if f.Songs != tc.songs || f.StartSong != tc.start || f.Speed != tc.speed {
				t.Errorf("songs/start/speed = %d/%d/$%08X, want %d/%d/$%08X",
					f.Songs, f.StartSong, f.Speed, tc.songs, tc.start, tc.speed)
			}
			if f.Name != tc.name || f.Author != tc.author || f.Released != tc.released {
				t.Errorf("strings = %q %q %q", f.Name, f.Author, f.Released)
			}
			if f.Clock != tc.clock || f.SIDModel != tc.model {
				t.Errorf("clock/model = %d/%d, want %d/%d", f.Clock, f.SIDModel, tc.clock, tc.model)
			}
			if f.StartPage != tc.startPg || f.PageLength != tc.pageLen {
				t.Errorf("reloc = %d/%d, want %d/%d", f.StartPage, f.PageLength, tc.startPg, tc.pageLen)
			}
			if !bytes.Equal(f.Body, raw[0x7e:]) {
				t.Errorf("body is not the file after the load address (len %d)", len(f.Body))
			}
		})
	}
}

func TestParseFixtureSubtunes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "Maduplec3.sid"))
	if err != nil {
		t.Skipf("fixture missing: %v", err)
	}
	f := mustParse(t, raw)
	// Speed $00000003: both subtunes use the CIA timer.
	for n := 1; n <= 2; n++ {
		got, err := f.Timing(n)
		if err != nil || got != TimingCIA {
			t.Errorf("Timing(%d) = %v, %v; want TimingCIA", n, got, err)
		}
	}
}

func TestParseVersions(t *testing.T) {
	tests := []struct {
		name  string
		b     []byte
		check func(t *testing.T, f *File)
	}{
		{"v1 has no flags and uses 0x76 header", header("PSID", 1, nil, data...), func(t *testing.T, f *File) {
			if len(f.Body) != 2 || f.Body[0] != 0x60 {
				t.Errorf("body = % X", f.Body)
			}
			if f.Clock != ClockUnknown || f.SIDModel != SIDModelUnknown || f.MUS || f.PlaySIDSpecific {
				t.Errorf("v1 flags should be zero: %+v", f)
			}
		}},
		{"v2 flags bits", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x76:], 0x0001|0x0002|0x000c|0x0030)
		}, data...), func(t *testing.T, f *File) {
			if !f.MUS || !f.PlaySIDSpecific || f.C64BASIC {
				t.Errorf("MUS/PlaySID = %v/%v", f.MUS, f.PlaySIDSpecific)
			}
			if f.Clock != ClockPALNTSC || f.SIDModel != SIDModelBoth {
				t.Errorf("clock/model = %d/%d", f.Clock, f.SIDModel)
			}
			if f.SID2Model != SIDModelUnknown || f.SID3Model != SIDModelUnknown {
				t.Errorf("v2 must ignore second/third model bits: %d/%d", f.SID2Model, f.SID3Model)
			}
		}},
		{"v2 ignores SID address bytes", header("PSID", 2, func(h []byte) {
			h[0x7a] = 0x42
			h[0x7b] = 0x44
		}, data...), func(t *testing.T, f *File) {
			if f.SecondSID != 0 || f.ThirdSID != 0 {
				t.Errorf("v2 SID addresses = $%04X $%04X, want none", f.SecondSID, f.ThirdSID)
			}
		}},
		{"v3 second model and address", header("PSID", 3, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x76:], 0x0080) // SID2 bits 6-7 = 10 (8580)
			h[0x7a] = 0x42
			h[0x7b] = 0x44
		}, data...), func(t *testing.T, f *File) {
			if f.SID2Model != SIDModel8580 {
				t.Errorf("SID2Model = %d, want 8580", f.SID2Model)
			}
			if f.SecondSID != 0xd420 {
				t.Errorf("SecondSID = $%04X, want $D420", f.SecondSID)
			}
			if f.ThirdSID != 0 {
				t.Errorf("v3 ThirdSID = $%04X, want none", f.ThirdSID)
			}
		}},
		{"v4 third model and address", header("PSID", 4, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x76:], 0x0300) // SID3 bits 8-9 = 11 (both)
			h[0x7a] = 0x44
			h[0x7b] = 0xfe
		}, data...), func(t *testing.T, f *File) {
			if f.SID3Model != SIDModelBoth {
				t.Errorf("SID3Model = %d, want both", f.SID3Model)
			}
			if f.SecondSID != 0xd440 || f.ThirdSID != 0xdfe0 {
				t.Errorf("SecondSID/ThirdSID = $%04X/$%04X, want $D440/$DFE0", f.SecondSID, f.ThirdSID)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, mustParse(t, tc.b))
		})
	}
}

func TestSIDAddressRules(t *testing.T) {
	tests := []struct {
		b    byte
		want uint16
	}{
		{0x00, 0},      // no second SID
		{0x41, 0},      // below $D420
		{0x42, 0xd420}, // first valid
		{0x43, 0},      // odd value
		{0x7e, 0xd7e0},
		{0x7f, 0},      // odd
		{0x80, 0},      // $D800 area, invalid
		{0xc0, 0},      // invalid
		{0xde, 0},      // $DDE0, invalid
		{0xe0, 0xde00}, // valid
		{0xfe, 0xdfe0}, // last valid
		{0xff, 0},      // odd
	}
	for _, tc := range tests {
		f := mustParse(t, header("PSID", 3, func(h []byte) { h[0x7a] = tc.b }, data...))
		if f.SecondSID != tc.want {
			t.Errorf("byte $%02X: SecondSID = $%04X, want $%04X", tc.b, f.SecondSID, tc.want)
		}
	}
}

func TestThirdSIDSameAsSecondIsIgnored(t *testing.T) {
	f := mustParse(t, header("PSID", 4, func(h []byte) {
		h[0x7a] = 0x42
		h[0x7b] = 0x42
	}, data...))
	if f.SecondSID != 0xd420 || f.ThirdSID != 0 {
		t.Errorf("SecondSID/ThirdSID = $%04X/$%04X, want $D420/none", f.SecondSID, f.ThirdSID)
	}
}

func TestParseLoadAddress(t *testing.T) {
	t.Run("from data", func(t *testing.T) {
		f := mustParse(t, header("PSID", 2, nil, 0x34, 0x12, 0xaa))
		if !f.LoadInData || f.LoadAddress != 0x1234 || !bytes.Equal(f.Body, []byte{0xaa}) {
			t.Errorf("load $%04X in data %v body % X", f.LoadAddress, f.LoadInData, f.Body)
		}
	})
	t.Run("explicit", func(t *testing.T) {
		f := mustParse(t, header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x08:], 0x0800)
		}, 0x34, 0x12, 0xaa))
		if f.LoadInData || f.LoadAddress != 0x0800 || !bytes.Equal(f.Body, []byte{0x34, 0x12, 0xaa}) {
			t.Errorf("load $%04X in data %v body % X", f.LoadAddress, f.LoadInData, f.Body)
		}
	})
	t.Run("explicit load keeps init zero raw", func(t *testing.T) {
		f := mustParse(t, header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0)
		}, 0x00, 0x10, 0x60))
		if f.InitAddress != 0 || f.LoadAddress != 0x1000 {
			t.Errorf("init %04X load %04X", f.InitAddress, f.LoadAddress)
		}
	})
}

func TestParseStrings(t *testing.T) {
	tests := []struct {
		name    string
		version uint16
		raw     []byte
		want    string
	}{
		{"ascii stops at NUL", 2, []byte("AB\x00CD"), "AB"},
		{"cp1252 euro sign in v2", 2, []byte{0x80}, "€"},
		{"cp1252 in v3 keeps Latin-1 range", 3, []byte{0xe9}, "é"},
		{"v3 does not read UTF-8", 3, []byte{0xc3, 0xa9}, "Ã©"},
		{"v4 reads Windows-1252 too", 4, []byte{0xc3, 0xa9}, "Ã©"},
		{"v4 maps the $80-$9F range", 4, []byte{0xe9, 0x80}, "é€"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := mustParse(t, header("PSID", tc.version, func(h []byte) {
				clear(h[0x16:0x36])
				copy(h[0x16:], tc.raw)
			}, data...))
			if f.Name != tc.want {
				t.Errorf("Name = %q, want %q", f.Name, tc.want)
			}
		})
	}
}

func TestSongLimits(t *testing.T) {
	f := mustParse(t, header("PSID", 2, func(h []byte) {
		binary.BigEndian.PutUint16(h[0x0e:], 256)
		binary.BigEndian.PutUint16(h[0x10:], 256)
	}, data...))
	if f.Songs != 256 || f.StartSong != 256 {
		t.Errorf("songs/start = %d/%d, want 256/256", f.Songs, f.StartSong)
	}
}

func TestParseErrors(t *testing.T) {
	valid := header("PSID", 2, nil, data...)
	tests := []struct {
		name string
		b    []byte
		want error
	}{
		{"empty", nil, ErrTruncated},
		{"magic only", []byte("PSID"), ErrTruncated},
		{"bad magic", header("PSIX", 2, nil, data...), ErrBadMagic},
		{"version 0", header("PSID", 0, nil, data...), ErrUnsupportedVersion},
		{"version 6", header("PSID", 6, nil, data...), ErrUnsupportedVersion},
		{"RSID version 1", header("RSID", 1, nil, data...), ErrUnsupportedVersion},
		{"v1 header truncated", valid[:0x70], ErrTruncated},
		{"v2 header truncated", valid[:0x7b], ErrTruncated},
		{"data offset mismatch", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x06:], 0x76)
		}, data...), ErrInvalidHeader},
		{"zero songs", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0e:], 0)
		}, data...), ErrInvalidHeader},
		{"start song zero", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x10:], 0)
		}, data...), ErrStartSong},
		{"start song past count", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0e:], 3)
			binary.BigEndian.PutUint16(h[0x10:], 4)
		}, data...), ErrStartSong},
		{"page length without page", header("PSID", 2, func(h []byte) {
			h[0x78] = 0
			h[0x79] = 3
		}, data...), ErrInvalidHeader},
		{"page length with $FF page", header("PSID", 2, func(h []byte) {
			h[0x78] = 0xff
			h[0x79] = 1
		}, data...), ErrInvalidHeader},
		{"no load address bytes", header("PSID", 2, nil, 0x00), ErrTruncated},
		{"no C64 data", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x08:], 0x0800)
		}), ErrTruncated},
		{"data runs past $FFFF", header("PSID", 2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x08:], 0xfff0)
		}, make([]byte, 17)...), ErrDataRange},
		{"load from data runs past $FFFF", header("PSID", 2, nil, append([]byte{0xf0, 0xff}, make([]byte, 17)...)...), ErrDataRange},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Parse(tc.b)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Parse error = %v, want %v", err, tc.want)
			}
			if f != nil {
				t.Errorf("Parse returned a file with the error")
			}
		})
	}
}

func TestDataEndingAtTopOfMemory(t *testing.T) {
	f := mustParse(t, header("PSID", 2, func(h []byte) {
		binary.BigEndian.PutUint16(h[0x08:], 0xfff0)
	}, make([]byte, 16)...))
	if f.LoadAddress != 0xfff0 || len(f.Body) != 16 {
		t.Errorf("load $%04X len %d", f.LoadAddress, len(f.Body))
	}
}

// rsid returns an RSID v2 tune with a valid default header; edit changes it.
func rsid(version uint16, edit func(h []byte), body ...byte) []byte {
	return header("RSID", version, func(h []byte) {
		binary.BigEndian.PutUint16(h[0x08:], 0)
		binary.BigEndian.PutUint16(h[0x0a:], 0x0900)
		binary.BigEndian.PutUint16(h[0x0c:], 0)
		binary.BigEndian.PutUint32(h[0x12:], 0)
		if edit != nil {
			edit(h)
		}
	}, body...)
}

// rsidData is a body that loads at $0801.
var rsidData = []byte{0x01, 0x08, 0xea, 0x60}

func TestRSIDAccepted(t *testing.T) {
	tests := []struct {
		name string
		b    []byte
		init uint16
	}{
		{"v2 init in RAM", rsid(2, nil, rsidData...), 0x0900},
		{"v4 init at $9FFF", rsid(4, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0x9fff)
		}, rsidData...), 0x9fff},
		{"init at $C000", rsid(3, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0xc000)
		}, rsidData...), 0xc000},
		{"init 0 means load address", rsid(3, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0)
		}, rsidData...), 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := mustParse(t, tc.b)
			if !f.RSID || !f.LoadInData || f.InitAddress != tc.init {
				t.Errorf("RSID=%v inData=%v init=$%04X", f.RSID, f.LoadInData, f.InitAddress)
			}
			if f.LoadAddress != 0x0801 {
				t.Errorf("load = $%04X, want $0801", f.LoadAddress)
			}
		})
	}
}

func TestRSIDBasicFlag(t *testing.T) {
	f := mustParse(t, rsid(2, func(h []byte) {
		binary.BigEndian.PutUint16(h[0x76:], 0x0002)
		binary.BigEndian.PutUint16(h[0x0a:], 0)
	}, rsidData...))
	if !f.C64BASIC || f.PlaySIDSpecific {
		t.Errorf("C64BASIC=%v PlaySIDSpecific=%v, want BASIC only", f.C64BASIC, f.PlaySIDSpecific)
	}
}

func TestRSIDPSIDFlagBit(t *testing.T) {
	f := mustParse(t, header("PSID", 2, func(h []byte) {
		binary.BigEndian.PutUint16(h[0x76:], 0x0002)
	}, data...))
	if f.C64BASIC || !f.PlaySIDSpecific {
		t.Errorf("PSID bit 1 should be PlaySIDSpecific: BASIC=%v PlaySID=%v", f.C64BASIC, f.PlaySIDSpecific)
	}
}

func TestRSIDErrors(t *testing.T) {
	tests := []struct {
		name string
		b    []byte
	}{
		{"load address set", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x08:], 0x0801)
		}, rsidData...)},
		{"play address set", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0c:], 0x1003)
		}, rsidData...)},
		{"speed set", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint32(h[0x12:], 1)
		}, rsidData...)},
		{"load below $07E8", rsid(2, nil, 0xe0, 0x07, 0xea, 0x60)},
		{"init in $A000 ROM", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0xa000)
		}, rsidData...)},
		{"init in $D000 I/O", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0xd000)
		}, rsidData...)},
		{"init below $07E8", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x0a:], 0x07e7)
		}, rsidData...)},
		{"BASIC flag with init set", rsid(2, func(h []byte) {
			binary.BigEndian.PutUint16(h[0x76:], 0x0002)
		}, rsidData...)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.b); !errors.Is(err, ErrRSID) {
				t.Fatalf("Parse error = %v, want ErrRSID", err)
			}
		})
	}
}

func TestTiming(t *testing.T) {
	tests := []struct {
		name    string
		version uint16
		flags   uint16
		songs   uint16
		speed   uint32
		want    map[int]Timing
	}{
		{"v1 speed bit per song", 1, 0, 2, 0x2, map[int]Timing{1: TimingVBlank, 2: TimingCIA}},
		{"v1 wraps after 32 songs", 1, 0, 40, 0x1, map[int]Timing{1: TimingCIA, 32: TimingVBlank, 33: TimingCIA, 34: TimingVBlank}},
		{"v2NG caps at bit 31", 2, 0, 40, 0x1, map[int]Timing{1: TimingCIA, 33: TimingVBlank}},
		{"v2NG PlaySID-specific wraps", 2, 0x0002, 40, 0x1, map[int]Timing{33: TimingCIA, 34: TimingVBlank}},
		{"v3 PlaySID-specific wraps", 3, 0x0002, 40, 0x1, map[int]Timing{1: TimingCIA, 33: TimingCIA, 34: TimingVBlank}},
		{"v3 caps at bit 31", 3, 0, 40, 0x80000000, map[int]Timing{31: TimingVBlank, 32: TimingCIA, 33: TimingCIA, 40: TimingCIA}},
		{"v3 cap ignores bit 0 above 32", 3, 0, 40, 0x1, map[int]Timing{1: TimingCIA, 33: TimingVBlank, 40: TimingVBlank}},
		{"v4 without PlaySID caps", 4, 0, 40, 0x1, map[int]Timing{1: TimingCIA, 33: TimingVBlank}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := mustParse(t, header("PSID", tc.version, func(h []byte) {
				if tc.version >= 2 {
					binary.BigEndian.PutUint16(h[0x76:], tc.flags)
				}
				binary.BigEndian.PutUint16(h[0x0e:], tc.songs)
				binary.BigEndian.PutUint32(h[0x12:], tc.speed)
			}, data...))
			for song, want := range tc.want {
				got, err := f.Timing(song)
				if err != nil || got != want {
					t.Errorf("Timing(%d) = %v, %v; want %v", song, got, err, want)
				}
			}
		})
	}
}

func TestTimingRSIDAndRange(t *testing.T) {
	f := mustParse(t, rsid(2, nil, rsidData...))
	if got, err := f.Timing(1); err != nil || got != TimingCIA {
		t.Errorf("RSID Timing(1) = %v, %v; want TimingCIA", got, err)
	}
	for _, n := range []int{0, 2} {
		if _, err := f.Timing(n); !errors.Is(err, ErrSubtune) {
			t.Errorf("Timing(%d) error = %v, want ErrSubtune", n, err)
		}
	}
}
