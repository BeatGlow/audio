package songlengths

import (
	"bytes"
	"encoding/hex"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/hvsctest"
)

// refEntry is one line of Songlengths.md5 read by the test's own simple
// parser, which does not share code with the package.
type refEntry struct {
	key     [16]byte
	lengths []time.Duration
}

func readReference(t testing.TB) []refEntry {
	t.Helper()
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		t.Fatal(err)
	}
	var out []refEntry
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == ';' || line[0] == '[' {
			continue
		}
		hexKey, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("bad line %q", line)
		}
		var e refEntry
		if _, err := hex.Decode(e.key[:], []byte(hexKey)); err != nil {
			t.Fatalf("bad key %q: %v", hexKey, err)
		}
		for _, f := range strings.Fields(value) {
			e.lengths = append(e.lengths, refDuration(t, f))
		}
		out = append(out, e)
	}
	return out
}

func refDuration(t testing.TB, s string) time.Duration {
	t.Helper()
	whole, frac, _ := strings.Cut(s, ".")
	mm, ss, ok := strings.Cut(whole, ":")
	if !ok {
		t.Fatalf("bad length %q", s)
	}
	m, err1 := strconv.Atoi(mm)
	sec, err2 := strconv.Atoi(ss)
	if err1 != nil || err2 != nil {
		t.Fatalf("bad length %q", s)
	}
	d := time.Duration(m*60+sec) * time.Second
	if frac != "" {
		ms, err := strconv.Atoi((frac + "00")[:3])
		if err != nil {
			t.Fatalf("bad length %q", s)
		}
		d += time.Duration(ms) * time.Millisecond
	}
	return d
}

func equalLengths(a, b []time.Duration) bool {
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

func TestBuiltinRoundTrip(t *testing.T) {
	ref := readReference(t)
	db := Builtin()
	if db.Len() != len(ref) {
		t.Fatalf("Len = %d, want %d", db.Len(), len(ref))
	}
	subtunes, fractional := 0, 0
	for _, e := range ref {
		got, ok := db.Lookup(e.key)
		if !ok {
			t.Fatalf("%x missing", e.key)
		}
		if !equalLengths(got, e.lengths) {
			t.Fatalf("%x = %v, want %v", e.key, got, e.lengths)
		}
		subtunes += len(got)
		for _, d := range got {
			if d%time.Second != 0 {
				fractional++
			}
		}
	}
	t.Logf("%d tunes, %d subtunes, %d with milliseconds", len(ref), subtunes, fractional)
	if fractional == 0 {
		t.Fatal("no entry with milliseconds; the reference did not exercise them")
	}
}

func TestGeneratedTableIsCurrent(t *testing.T) {
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		t.Fatal(err)
	}
	want, err := Generate(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("songlengths_table.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("songlengths_table.go is out of date; run go generate")
	}
}

func TestParseFullFileMatchesBuiltin(t *testing.T) {
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		t.Fatal(err)
	}
	db, err := Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if db.table != builtinTable || db.index != builtinIndex {
		t.Fatal("Parse of the bundled file differs from the generated table")
	}
	if db.Skipped() != 0 {
		t.Fatalf("Skipped = %d, want 0", db.Skipped())
	}
}

func TestLookupMisses(t *testing.T) {
	ref := readReference(t)
	have := make(map[[8]byte]bool, len(ref))
	for _, e := range ref {
		have[[8]byte(e.key[:8])] = true
	}
	db := Builtin()
	rng := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		var k [16]byte
		for i := range k {
			k[i] = byte(rng.Uint32())
		}
		if have[[8]byte(k[:8])] {
			continue
		}
		if l, ok := db.Lookup(k); ok {
			t.Fatalf("%x found %v", k, l)
		}
	}
	// Keys outside the table range and an empty database.
	if _, ok := db.Lookup([16]byte{}); ok {
		t.Error("all-zero key found")
	}
	if _, ok := db.Lookup([16]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}); ok {
		t.Error("all-ones key found")
	}
	if _, ok := (&DB{}).Lookup([16]byte{1}); ok {
		t.Error("empty database found a key")
	}
}

func TestEveryRestartInterval(t *testing.T) {
	ref := readReference(t)
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		t.Fatal(err)
	}
	for _, shift := range []uint{0, 1, 3, 6, 9} {
		p := parseText(raw)
		es, _ := p.unique(true)
		table, index := encode(es, p.slab, shift)
		db := newDB(string(table), string(index), shift)
		for _, e := range ref {
			got, ok := db.Lookup(e.key)
			if !ok || !equalLengths(got, e.lengths) {
				t.Fatalf("shift %d: %x = %v, %v", shift, e.key, got, ok)
			}
		}
	}
}

func TestParseHandWritten(t *testing.T) {
	const text = "[Database]\r\n" +
		"; /A/first.sid\r\n" +
		"00000000000000010000000000000000=1:02 0:03.5 10:00.250\r\n" +
		"\r\n" +
		"; old format with attributes and upper case hex\n" +
		"000000000000000A0000000000000000=3:57 0:06(G) 0:02(MZ)\n" +
		"; highest possible key\n" +
		"ffffffffffffffffffffffffffffffff=0:01\n" +
		"; same key again, first wins\n" +
		"00000000000000010000000000000000=9:59\n" +
		"; malformed lines follow\n" +
		"000000000000000000000000000000=1:00\n" + // key too short
		"000000000000000g0000000000000000=1:00\n" + // not hex
		"00000000000000020000000000000000 1:00\n" + // no equals sign
		"00000000000000030000000000000000=\n" + // no lengths
		"00000000000000040000000000000000=1:00 oops\n" + // one bad length
		"00000000000000050000000000000000=1:2:3\n" +
		"00000000000000060000000000000000=1:000\n" +
		"00000000000000070000000000000000=1:00.1234\n" +
		"00000000000000080000000000000000=1:00(G\n" +
		"00000000000000090000000000000000=:30\n" +
		"000000000000000b0000000000000000=1:30" // no final newline
	db, err := Parse(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if db.Len() != 4 {
		t.Errorf("Len = %d, want 4", db.Len())
	}
	if db.Skipped() != 10 {
		t.Errorf("Skipped = %d, want 10", db.Skipped())
	}
	s := time.Second
	for _, c := range []struct {
		key  string
		want []time.Duration
	}{
		{"00000000000000010000000000000000", []time.Duration{62 * s, 3500 * time.Millisecond, 600*s + 250*time.Millisecond}},
		{"000000000000000a0000000000000000", []time.Duration{237 * s, 6 * s, 2 * s}},
		{"ffffffffffffffffffffffffffffffff", []time.Duration{1 * s}},
		{"000000000000000b0000000000000000", []time.Duration{90 * s}},
	} {
		var k [16]byte
		if _, err := hex.Decode(k[:], []byte(c.key)); err != nil {
			t.Fatal(err)
		}
		got, ok := db.Lookup(k)
		if !ok || !equalLengths(got, c.want) {
			t.Errorf("%s = %v, %v; want %v", c.key, got, ok, c.want)
		}
	}
	if _, ok := db.Lookup([16]byte{7: 4}); ok {
		t.Error("a line with a bad length was kept")
	}
}

func TestParseEmpty(t *testing.T) {
	db, err := Parse(strings.NewReader("[Database]\n; nothing\n"))
	if err != nil {
		t.Fatal(err)
	}
	if db.Len() != 0 {
		t.Errorf("Len = %d", db.Len())
	}
	if _, ok := db.Lookup([16]byte{}); ok {
		t.Error("found a key in an empty database")
	}
}

func TestGenerateRejectsClashAndJunk(t *testing.T) {
	clash := "00000000000000010000000000000001=1:00\n00000000000000010000000000000002=2:00\n"
	if _, err := Generate(strings.NewReader(clash)); err == nil {
		t.Error("shared prefix accepted")
	}
	if _, err := Generate(strings.NewReader("junk line\n")); err == nil {
		t.Error("junk line accepted")
	}
	// Parse keeps the first of two clashing tunes instead of failing.
	db, err := Parse(strings.NewReader(clash))
	if err != nil || db.Len() != 1 {
		t.Errorf("Parse = %v, %v", db, err)
	}
}

// refLengths finds the lengths of a SID file in the reference text.
func refLengths(t *testing.T, ref []refEntry, key [16]byte) []time.Duration {
	t.Helper()
	for _, e := range ref {
		if e.key == key {
			return e.lengths
		}
	}
	t.Fatalf("%x not in the reference", key)
	return nil
}

func TestLookupFileOnFixtures(t *testing.T) {
	ref := readReference(t)
	files, err := filepath.Glob("../../testdata/*.sid")
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, name := range files {
		sid, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := Builtin().LookupFile(sid)
		if !ok {
			t.Errorf("%s not found", name)
			continue
		}
		if want := refLengths(t, ref, MD5(sid)); !equalLengths(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

func TestCommando(t *testing.T) {
	sid, err := os.ReadFile(filepath.Join(hvsctest.Dir(t), "MUSICIANS/H/Hubbard_Rob/Commando.sid"))
	if err != nil {
		t.Skipf("HVSC tune not available: %v", err)
	}
	if got := hex.EncodeToString(sumSlice(MD5(sid))); got != "6d019ecba831a9f853675aac29a61c10" {
		t.Fatalf("MD5 = %s", got)
	}
	l, ok := Builtin().LookupFile(sid)
	if !ok || len(l) != 19 {
		t.Fatalf("lookup = %v, %v", l, ok)
	}
	if want := 235*time.Second + 594*time.Millisecond; l[0] != want {
		t.Errorf("subtune 1 = %v, want %v", l[0], want)
	}
}

func sumSlice(s [16]byte) []byte { return s[:] }

// psidFile builds a file the way HVSC's fingerprint test cases are laid out.
type psidFile struct {
	id       string
	version  uint16
	load     uint16
	songs    uint16
	speed    uint32
	flags    uint16
	dataSize int // bytes after the header, a 0x22 filler after the first two 0x11
}

func (p psidFile) bytes() []byte {
	hdr := 0x76
	if p.version >= 2 {
		hdr = 0x7c
	}
	b := make([]byte, hdr, hdr+p.dataSize)
	copy(b, p.id)
	b[5] = byte(p.version)
	b[7] = byte(hdr)
	b[8], b[9] = byte(p.load>>8), byte(p.load)
	b[10], b[11] = 0x1f, 0x00 // init
	b[14], b[15] = byte(p.songs>>8), byte(p.songs)
	b[17] = 1
	b[18], b[19], b[20], b[21] = byte(p.speed>>24), byte(p.speed>>16), byte(p.speed>>8), byte(p.speed)
	if p.version >= 2 {
		b[0x76], b[0x77] = byte(p.flags>>8), byte(p.flags)
	}
	for i := 0; i < p.dataSize; i++ {
		switch {
		case i < 2 && p.load == 0:
			b = append(b, 0x11)
		default:
			b = append(b, 0x22)
		}
	}
	return b
}

// TestLegacyMD5 checks the fingerprint against the test cases HVSC
// publishes for its Sid2Md5 script. The files are rebuilt from their header
// fields because the originals are 64 KiB each.
func TestLegacyMD5(t *testing.T) {
	const full = 65538 // load address plus 64 KiB of data
	for _, c := range []struct {
		name string
		file psidFile
		want string
	}{
		{"PSID_V1", psidFile{"PSID", 1, 0, 0x55, 0x44332211, 0, full}, "b2a38001e8ad7f17f41ecea4feeaf296"},
		{"PSID_V1_MINIMUM_LENGTH", psidFile{"PSID", 1, 0, 0x55, 0x44332211, 0, 3}, "fe8158fe5ea7f7b9a1871e0b98687a36"},
		{"PSID_V1_MINIMUM_LENGTH_LOAD_IN_HEADER", psidFile{"PSID", 1, 0x1111, 0x55, 0x44332211, 0, 1}, "fe8158fe5ea7f7b9a1871e0b98687a36"},
		{"PSID_V2_NTSC", psidFile{"PSID", 2, 0, 0x55, 0x44332211, 0x0008, full}, "4717c025ce8ca6e28e1471c33b73b978"},
		{"PSID_V2_NTSC_PSIDspecific", psidFile{"PSID", 2, 0, 0x55, 0x44332211, 0x000a, full}, "6d66854028304b6e3b0274b228a1223b"},
		{"PSID_V2_PAL", psidFile{"PSID", 2, 0, 0x55, 0x44332211, 0x0000, full}, "b2a38001e8ad7f17f41ecea4feeaf296"},
		{"PSID_V2_PAL_PSIDspecific", psidFile{"PSID", 2, 0, 0x55, 0x44332211, 0x0002, full}, "4ff331433cd0749e72b1a042ef1e63dc"},
		{"PSID_SPEED_FLAG_NEW_WAY", psidFile{"PSID", 2, 0, 0x100, 0x80000001, 0x0014, full}, "8e7d9d013af51a430ad56f09800150f2"},
		{"PSID_SPEED_FLAG_OLD_WAY", psidFile{"PSID", 2, 0, 0x100, 0x80000001, 0x0016, full}, "7f1075d5772a5f3d876b36d9f80a3407"},
		{"RSID_MAX_NUM_OF_SONGS", psidFile{"RSID", 2, 0, 0x100, 0x44332211, 0, 20}, "7ec997d67431bebf095139de1699de58"},
		{"RSID_MINIMUM_LENGTH", psidFile{"RSID", 2, 0, 0x55, 0x44332211, 0, 3}, "f931ece9942161b3f9582143d7aa47c9"},
		{"RSID_MINIMUM_LENGTH_LOAD_IN_HEADER", psidFile{"RSID", 2, 0x1111, 0x55, 0x44332211, 0, 1}, "f931ece9942161b3f9582143d7aa47c9"},
		{"RSID_NTSC", psidFile{"RSID", 2, 0, 0x55, 0x44332211, 0x0008, full}, "5a5236e384f4d45cf82aa4669d364e23"},
		{"RSID_PAL", psidFile{"RSID", 2, 0, 0x55, 0x44332211, 0, full}, "2d71543883b1acd97f4f79ece62c591c"},
		{"RSID_PAL_LOAD_IN_HEADER", psidFile{"RSID", 2, 0x1111, 0x55, 0x44332211, 0, 65536}, "2d71543883b1acd97f4f79ece62c591c"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sum, ok := LegacyMD5(c.file.bytes())
			if !ok {
				t.Fatal("not recognised as a SID file")
			}
			if got := hex.EncodeToString(sum[:]); got != c.want {
				t.Errorf("LegacyMD5 = %s, want %s", got, c.want)
			}
		})
	}
}

func TestLegacyMD5Rejects(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty":      nil,
		"short":      []byte("PSID"),
		"wrong id":   append([]byte("MUS!"), make([]byte, 0x80)...),
		"lower case": append([]byte("psid"), make([]byte, 0x80)...),
	} {
		if _, ok := LegacyMD5(b); ok {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestLookupFileFallsBackToLegacyKey(t *testing.T) {
	sid := psidFile{"PSID", 2, 0x1000, 3, 0x5, 0x0008, 100}.bytes()
	old, ok := LegacyMD5(sid)
	if !ok {
		t.Fatal("legacy hash failed")
	}
	db, err := Parse(strings.NewReader(hex.EncodeToString(old[:]) + "=1:00 0:30(G) 0:05\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := db.LookupFile(sid)
	want := []time.Duration{60 * time.Second, 30 * time.Second, 5 * time.Second}
	if !ok || !equalLengths(got, want) {
		t.Errorf("LookupFile = %v, %v; want %v", got, ok, want)
	}
	if _, ok := db.LookupFile(psidFile{"PSID", 2, 0x1000, 4, 0x5, 0x0008, 100}.bytes()); ok {
		t.Error("a different tune matched")
	}
	if _, ok := db.LookupFile([]byte("not a sid file")); ok {
		t.Error("garbage matched")
	}
}
