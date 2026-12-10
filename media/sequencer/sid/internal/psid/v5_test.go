package psid

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// panTables are the SID panning assignments the SID file format document
// lists for 1 to 15 chips, per mode and layout. The strings were extracted
// from the tables in SID_file_format.txt (HVSC), not from this package.
var panTables = map[[2]int][15]string{
	{int(PanDirect), int(PanStandard)}:     {"C", "LR", "LRL", "LRLR", "LRLRL", "LRLRLR", "LRLRLRL", "LRLRLRLR", "LRLRLRLRL", "LRLRLRLRLR", "LRLRLRLRLRL", "LRLRLRLRLRLR", "LRLRLRLRLRLRL", "LRLRLRLRLRLRLR", "LRLRLRLRLRLRLRL"},
	{int(PanDirect), int(PanLCR)}:          {"C", "LC", "LCR", "LCRL", "LCRLC", "LCRLCR", "LCRLCRL", "LCRLCRLC", "LCRLCRLCR", "LCRLCRLCRL", "LCRLCRLCRLC", "LCRLCRLCRLCR", "LCRLCRLCRLCRL", "LCRLCRLCRLCRLC", "LCRLCRLCRLCRLCR"},
	{int(PanDirect), int(PanCenterFirst)}:  {"C", "CC", "CLR", "CCLR", "CCCLR", "CCLRLR", "CCCLRLR", "CCCCLRLR", "CCCLRLRLR", "CCCCLRLRLR", "CCCCCLRLRLR", "CCCCLRLRLRLR", "CCCCCLRLRLRLR", "CCCCCCLRLRLRLR", "CCCCCLRLRLRLRLR"},
	{int(PanDirect), int(PanCentered)}:     {"C", "CC", "CCC", "CCCC", "CCCCC", "CCCCCC", "CCCCCCC", "CCCCCCCC", "CCCCCCCCC", "CCCCCCCCCC", "CCCCCCCCCCC", "CCCCCCCCCCCC", "CCCCCCCCCCCCC", "CCCCCCCCCCCCCC", "CCCCCCCCCCCCCCC"},
	{int(PanReverse), int(PanStandard)}:    {"C", "RL", "RLR", "RLRL", "RLRLR", "RLRLRL", "RLRLRLR", "RLRLRLRL", "RLRLRLRLR", "RLRLRLRLRL", "RLRLRLRLRLR", "RLRLRLRLRLRL", "RLRLRLRLRLRLR", "RLRLRLRLRLRLRL", "RLRLRLRLRLRLRLR"},
	{int(PanReverse), int(PanLCR)}:         {"C", "RC", "RCL", "RCLR", "RCLRC", "RCLRCL", "RCLRCLR", "RCLRCLRC", "RCLRCLRCL", "RCLRCLRCLR", "RCLRCLRCLRC", "RCLRCLRCLRCL", "RCLRCLRCLRCLR", "RCLRCLRCLRCLRC", "RCLRCLRCLRCLRCL"},
	{int(PanReverse), int(PanCenterFirst)}: {"C", "CC", "RLC", "RLCC", "RLCCC", "RLRLCC", "RLRLCCC", "RLRLCCCC", "RLRLRLCCC", "RLRLRLCCCC", "RLRLRLCCCCC", "RLRLRLRLCCCC", "RLRLRLRLCCCCC", "RLRLRLRLCCCCCC", "RLRLRLRLRLCCCCC"},
	{int(PanReverse), int(PanCentered)}:    {"C", "CC", "CCC", "CCCC", "CCCCC", "CCCCCC", "CCCCCCC", "CCCCCCCC", "CCCCCCCCC", "CCCCCCCCCC", "CCCCCCCCCCC", "CCCCCCCCCCCC", "CCCCCCCCCCCCC", "CCCCCCCCCCCCCC", "CCCCCCCCCCCCCCC"},
	{int(PanGroup), int(PanStandard)}:      {"C", "LR", "LLR", "LLRR", "LLRRL", "LLRRLL", "LLRRLLR", "LLRRLLRR", "LLRRLLRRL", "LLRRLLRRLL", "LLRRLLRRLLR", "LLRRLLRRLLRR", "LLRRLLRRLLRRL", "LLRRLLRRLLRRLL", "LLRRLLRRLLRRLLR"},
	{int(PanGroup), int(PanLCR)}:           {"C", "LR", "LCR", "LCCR", "LLCRR", "LLCCRR", "LLCCCRR", "LLLCCRRR", "LLLCCCRRR", "LLCCRRLCCR", "LLCCRRLLCRR", "LLCCRRLLCCRR", "LLCCRRLLCCCRR", "LLCCRRLLLCCRRR", "LLCCRRLLLCCCRRR"},
	{int(PanGroup), int(PanCenterFirst)}:   {"C", "CC", "CLR", "CCLR", "CCCLR", "CCLLRR", "CCCLLRR", "CCCCLLRR", "CCCLLLRRR", "CCCCLLLRRR", "CCCCCLLLRRR", "CCCCLLRRLLRR", "CCCCCLLRRLLRR", "CCCCCCLLRRLLRR", "CCCCCLLLRRRLLRR"},
	{int(PanGroup), int(PanCentered)}:      {"C", "CC", "CCC", "CCCC", "CCCCC", "CCCCCC", "CCCCCCC", "CCCCCCCC", "CCCCCCCCC", "CCCCCCCCCC", "CCCCCCCCCCC", "CCCCCCCCCCCC", "CCCCCCCCCCCCC", "CCCCCCCCCCCCCC", "CCCCCCCCCCCCCCC"},
	{int(PanSpread), int(PanStandard)}:     {"C", "LR", "LLR", "LLRR", "LLLRR", "LLLRRR", "LLLLRRR", "LLLLRRRR", "LLLLLRRRR", "LLLLLRRRRR", "LLLLLLRRRRR", "LLLLLLRRRRRR", "LLLLLLLRRRRRR", "LLLLLLLRRRRRRR", "LLLLLLLLRRRRRRR"},
	{int(PanSpread), int(PanLCR)}:          {"C", "CC", "LCR", "LCCR", "LCCCR", "LLCCRR", "LLCCCRR", "LLCCCCRR", "LLLCCCRRR", "LLLCCCCRRR", "LLLCCCCCRRR", "LLLLCCCCRRRR", "LLLLCCCCCRRRR", "LLLLCCCCCCRRRR", "LLLLLCCCCCRRRRR"},
	{int(PanSpread), int(PanCenterFirst)}:  {"C", "CC", "CLR", "CCLR", "CCCLR", "CCLLRR", "CCCLLRR", "CCCCLLRR", "CCCLLLRRR", "CCCCLLLRRR", "CCCCCLLLRRR", "CCCCLLLLRRRR", "CCCCCLLLLRRRR", "CCCCCCLLLLRRRR", "CCCCCLLLLLRRRRR"},
	{int(PanSpread), int(PanCentered)}:     {"C", "CC", "CCC", "CCCC", "CCCCC", "CCCCCC", "CCCCCCC", "CCCCCCCC", "CCCCCCCCC", "CCCCCCCCCC", "CCCCCCCCCCC", "CCCCCCCCCCCC", "CCCCCCCCCCCCC", "CCCCCCCCCCCCCC", "CCCCCCCCCCCCCCC"},
}

func panString(p []Pan) string {
	var sb strings.Builder
	for _, v := range p {
		sb.WriteByte("LCR"[v+1])
	}
	return sb.String()
}

func TestPanPositionsMatchTheSpecTables(t *testing.T) {
	modes := []string{"direct", "reverse", "group", "spread"}
	layouts := []string{"standard", "lcr", "centerfirst", "centered"}
	for key, want := range panTables {
		for n := 1; n <= 15; n++ {
			got := panString(PanPositions(PanLayout(key[1]), PanMode(key[0]), n))
			if got != want[n-1] {
				t.Errorf("%s/%s with %d chips: %s, want %s", modes[key[0]], layouts[key[1]], n, got, want[n-1])
			}
		}
	}
}

// v5 builds a version 5 header. config and start are the bytes at +7A and
// +7B, flags the word at +76.
func v5(magic string, flags uint16, config, start byte, edit func(h []byte), body ...byte) []byte {
	return header(magic, 5, func(h []byte) {
		h[0x76], h[0x77] = byte(flags>>8), byte(flags)
		h[0x7a], h[0x7b] = config, start
		if edit != nil {
			edit(h)
		}
	}, body...)
}

func TestParseV5PanningAndChips(t *testing.T) {
	tests := []struct {
		name   string
		magic  string
		flags  uint16
		config byte
		start  byte
		addrs  []uint16
		layout PanLayout
		mode   PanMode
	}{
		{name: "single SID", magic: "PSID"},
		{name: "two SIDs", magic: "PSID", config: 0x02, addrs: []uint16{0xd420}},
		{name: "layout and mode", magic: "PSID", flags: 2<<6 | 3<<8, config: 0x03, addrs: []uint16{0xd420, 0xd440}, layout: PanCenterFirst, mode: PanSpread},
		{name: "step 0x40", magic: "PSID", flags: 1 << 6, config: 0x14, addrs: []uint16{0xd440, 0xd480, 0xd4c0}, layout: PanLCR},
		{name: "step 0x100 reaches DE00", magic: "PSID", config: 0x36, addrs: []uint16{0xd500, 0xd600, 0xd700, 0xde00, 0xdf00}},
		{name: "custom start", magic: "PSID", config: 0x03, start: 0x60, addrs: []uint16{0xd600, 0xd620}},
		{name: "start in the I/O block", magic: "PSID", config: 0x32, start: 0xe0, addrs: []uint16{0xde00}},
		{name: "invalid start uses the default", magic: "PSID", config: 0x02, start: 0x41, addrs: []uint16{0xd420}},
		{name: "alternating steps", magic: "PSID", config: 0x45, addrs: []uint16{0xd420, 0xd480, 0xd4a0, 0xd500}},
		{name: "alternating, second pair", magic: "PSID", config: 0x55, addrs: []uint16{0xd420, 0xd500, 0xd520, 0xd600}},
		{name: "alternating with start", magic: "PSID", config: 0x44, start: 0x60, addrs: []uint16{0xd600, 0xd620, 0xd680}},
		{name: "config 6", magic: "PSID", config: 0x64, addrs: []uint16{0xd500, 0xde00, 0xdf00}},
		{name: "reserved flag bits are ignored", magic: "PSID", flags: 0xf000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := mustParse(t, v5(tc.magic, tc.flags, tc.config, tc.start, nil, data...))
			if f.Version != 5 {
				t.Fatalf("version %d", f.Version)
			}
			if !slices.Equal(f.SIDAddrs, tc.addrs) {
				t.Errorf("SIDAddrs = %04X, want %04X", f.SIDAddrs, tc.addrs)
			}
			if f.PanLayout != tc.layout || f.PanMode != tc.mode {
				t.Errorf("pan layout/mode = %d/%d, want %d/%d", f.PanLayout, f.PanMode, tc.layout, tc.mode)
			}
			if f.SID2Model != SIDModelUnknown || f.SID3Model != SIDModelUnknown {
				t.Errorf("v5 read bits 6-9 as SID models: %d/%d", f.SID2Model, f.SID3Model)
			}
			if _, ok := f.Pan(len(f.SIDAddrs) + 1); !ok {
				t.Error("a version 5 header gives no pan hint")
			}
		})
	}
}

func TestV5MaximumChipCounts(t *testing.T) {
	// Maximum chips per configuration with the default start, from the document.
	want := map[byte]int{0: 15, 1: 15, 2: 12, 3: 6, 4: 15, 5: 12, 6: 4}
	for cfg, max := range want {
		for n := 2; n <= 15; n++ {
			b := v5("PSID", 0, cfg<<4|byte(n), 0, nil, data...)
			f, err := Parse(b)
			if n <= max {
				if err != nil || len(f.SIDAddrs) != n-1 {
					t.Errorf("config %d, %d chips: %v, %d addresses", cfg, n, err, len(f.SIDAddrs))
				}
				continue
			}
			if !errors.Is(err, ErrInvalidHeader) {
				t.Errorf("config %d, %d chips: err = %v, want ErrInvalidHeader", cfg, n, err)
			}
		}
	}
}

func TestV5IgnoresTheV4SIDBytesMeaning(t *testing.T) {
	// For v4, +7B = $42 would be a third SID. For v5 it only matters with a count.
	f := mustParse(t, v5("PSID", 0, 0, 0x42, nil, data...))
	if len(f.SIDAddrs) != 0 || f.SecondSID != 0 || f.ThirdSID != 0 {
		t.Errorf("start byte without a count made SIDs: %04X", f.SIDAddrs)
	}
}

func TestV5Rejects(t *testing.T) {
	tests := []struct {
		name string
		b    []byte
		want error
	}{
		{"count of one", v5("PSID", 0, 0x01, 0, nil, data...), ErrInvalidHeader},
		{"config 7", v5("PSID", 0, 0x72, 0, nil, data...), ErrInvalidHeader},
		{"config 15", v5("PSID", 0, 0xf2, 0, nil, data...), ErrInvalidHeader},
		{"config without count", v5("PSID", 0, 0x10, 0, nil, data...), ErrInvalidHeader},
		{"too many for the start", v5("PSID", 0, 0x34, 0xe0, nil, data...), ErrInvalidHeader},
		{"FM OPL overlaps a SID", v5("PSID", 1<<11, 0x36, 0, nil, data...), ErrInvalidHeader},
		{"data offset of version 1", header("PSID", 5, func(h []byte) { h[0x07] = 0x76 }, data...), ErrInvalidHeader},
		{"RSID with a play address", v5("RSID", 0, 0, 0, func(h []byte) { h[0x0d] = 3 }, data...), ErrRSID},
		{"version 6", header("PSID", 6, nil, data...), ErrUnsupportedVersion},
	}
	for _, tc := range tests {
		if _, err := Parse(tc.b); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestV5FMOPLWithoutOverlap(t *testing.T) {
	f := mustParse(t, v5("PSID", 1<<11, 0x03, 0, nil, data...))
	if !f.FMOPL {
		t.Error("FMOPL not set")
	}
	if g := mustParse(t, v5("PSID", 0, 0x03, 0, nil, data...)); g.FMOPL {
		t.Error("FMOPL set without the flag")
	}
}

func TestV5Strings(t *testing.T) {
	area := func(h []byte, s string) {
		clear(h[0x16:0x76])
		copy(h[0x16:], s)
	}
	tests := []struct {
		name                 string
		raw                  string
		wantName, wantAuthor string
		wantReleased         string
	}{
		{"packed", "Name\x00Author\x00Released\x00", "Name", "Author", "Released"},
		{"padded", "Name\x00\x00\x00Author\x00\x00Released", "Name", "Author", "Released"},
		{"long name", strings.Repeat("N", 40) + "\x00Author\x00Rel\x00", strings.Repeat("N", 40), "Author", "Rel"},
		{"released fills the area", "N\x00A\x00" + strings.Repeat("R", 92), "N", "A", strings.Repeat("R", 92)},
		{"windows-1252", "Caf\xe9\x00\x80\x00\x99\x00", "Café", "€", "™"},
		// Three 32 byte fields without a null in the first: the fixed layout.
		{"fallback fixed width", strings.Repeat("T", 32) + "Author" + strings.Repeat("\x00", 26) + "Released", strings.Repeat("T", 32), "Author", "Released"},
		{"fallback empty field", "Name\x00\x00\x00", "Name", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := mustParse(t, v5("PSID", 0, 0, 0, func(h []byte) { area(h, tc.raw) }, data...))
			if f.Name != tc.wantName || f.Author != tc.wantAuthor || f.Released != tc.wantReleased {
				t.Errorf("strings = %q %q %q, want %q %q %q", f.Name, f.Author, f.Released,
					tc.wantName, tc.wantAuthor, tc.wantReleased)
			}
		})
	}
}

func TestV4StringsStayFixedWidth(t *testing.T) {
	// A packed layout is a version 5 feature: v4 reads the 32 byte fields.
	f := mustParse(t, header("PSID", 4, func(h []byte) {
		clear(h[0x16:0x76])
		copy(h[0x16:], "Name\x00Author\x00Released\x00")
	}, data...))
	if f.Name != "Name" || f.Author != "" || f.Released != "" {
		t.Errorf("v4 strings = %q %q %q", f.Name, f.Author, f.Released)
	}
}

func TestV5EmbeddedSongLengths(t *testing.T) {
	table := []byte{0x02, 0x34, 0x05, 0x00, 0x00, 0x59, 0x09, 0x99}
	f := mustParse(t, v5("PSID", 1<<10, 0, 0, func(h []byte) { h[0x0f] = 2 }, append(slices.Clone(data), table...)...))
	want := []time.Duration{2*time.Minute + 34*time.Second + 500*time.Millisecond, 59*time.Second + 999*time.Millisecond}
	if !slices.Equal(f.SongLengths, want) {
		t.Errorf("SongLengths = %v, want %v", f.SongLengths, want)
	}
	if !slices.Equal(f.Body, data[2:]) {
		t.Errorf("Body = % x, want the code without the table", f.Body)
	}

	// Without the flag the same bytes stay in the body.
	g := mustParse(t, v5("PSID", 0, 0, 0, func(h []byte) { h[0x0f] = 2 }, append(slices.Clone(data), table...)...))
	if g.SongLengths != nil || len(g.Body) != len(data)-2+len(table) {
		t.Errorf("table without the flag: lengths %v, body %d bytes", g.SongLengths, len(g.Body))
	}
}

func TestV5EmbeddedSongLengthsRejected(t *testing.T) {
	for _, tc := range []struct {
		name  string
		table []byte
		want  error
	}{
		{"non-BCD digit", []byte{0x0a, 0x00, 0x00, 0x00}, ErrInvalidHeader},
		{"seconds over 59", []byte{0x00, 0x60, 0x00, 0x00}, ErrInvalidHeader},
		{"top millisecond digit", []byte{0x00, 0x01, 0x10, 0x00}, ErrInvalidHeader},
		{"no room for the table", nil, ErrTruncated},
	} {
		b := v5("PSID", 1<<10, 0, 0, nil, append(slices.Clone(data), tc.table...)...)
		if _, err := Parse(b); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestPanBeforeV5HasNoHint(t *testing.T) {
	for v := uint16(1); v <= 4; v++ {
		f := mustParse(t, header("PSID", v, nil, data...))
		if p, ok := f.Pan(3); ok || p != nil {
			t.Errorf("version %d: Pan = %v, %v", v, p, ok)
		}
	}
}

func TestV3AndV4AddressesFillSIDAddrs(t *testing.T) {
	f := mustParse(t, header("PSID", 4, func(h []byte) { h[0x7a], h[0x7b] = 0x44, 0xfe }, data...))
	if !slices.Equal(f.SIDAddrs, []uint16{0xd440, 0xdfe0}) {
		t.Errorf("v4 SIDAddrs = %04X", f.SIDAddrs)
	}
	f = mustParse(t, header("PSID", 3, func(h []byte) { h[0x7a], h[0x7b] = 0x44, 0xfe }, data...))
	if !slices.Equal(f.SIDAddrs, []uint16{0xd440}) {
		t.Errorf("v3 SIDAddrs = %04X", f.SIDAddrs)
	}
	f = mustParse(t, header("PSID", 4, func(h []byte) { h[0x7a], h[0x7b] = 0x44, 0x44 }, data...))
	if !slices.Equal(f.SIDAddrs, []uint16{0xd440}) {
		t.Errorf("v4 equal addresses: SIDAddrs = %04X", f.SIDAddrs)
	}
}
