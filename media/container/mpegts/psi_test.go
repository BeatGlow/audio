package mpegts

import (
	"bytes"
	"errors"
	"testing"
)

// TestCRCMatchesAnnexA checks the table-driven CRC_32 against the bit-serial
// decoder model of ITU-T H.222.0 Annex A.1, and against the published check
// value of the CRC-32/MPEG-2 algorithm that model implements.
func TestCRCMatchesAnnexA(t *testing.T) {
	if got := crc32([]byte("123456789")); got != 0x0376E6E7 {
		t.Errorf("check value %#08x, want 0x0376e6e7", got)
	}
	for _, data := range [][]byte{nil, {0}, {0xFF, 0x01}, patSection(program{1, 0x1000}), bytes.Repeat([]byte{0xA5, 0x3C, 0x01}, 100)} {
		if got, want := crc32(data), annexA(data); got != want {
			t.Errorf("%x: table %#08x, model %#08x", data, got, want)
		}
	}
	// Annex A: a section with the right CRC_32 leaves every register at zero.
	if r := annexA(patSection(program{1, 0x1000})); r != 0 {
		t.Errorf("register %#08x after a good section", r)
	}
}

func TestParsePATAndPMT(t *testing.T) {
	// Table 2-30: program 0 gives the network PID, the others their PMT PIDs.
	pat, err := parseSection(patSection(program{0, 0x10}, program{7, 0x1234}, program{8, 0x1FF0}))
	if err != nil {
		t.Fatal(err)
	}
	programs, err := parsePAT(pat)
	if err != nil || len(programs) != 3 || programs[1] != (program{7, 0x1234}) || programs[2].pid != 0x1FF0 {
		t.Fatalf("PAT %+v, %v", programs, err)
	}
	if pat.idExt != 1 || !pat.current || pat.number != 0 || pat.last != 0 {
		t.Errorf("PAT header %+v", pat)
	}

	// Table 2-33, with a descriptor loop on one stream and a stream after it.
	ac3 := []byte{0x6A, 1, 0x00}
	pmt, err := parseSection(pmtSection(7, 0x100,
		streamSpec{0x1B, 0x100, nil}, streamSpec{0x06, 0x101, ac3}, streamSpec{0x0F, 0x102, nil}))
	if err != nil {
		t.Fatal(err)
	}
	streams, err := parsePMT(pmt)
	if err != nil || len(streams) != 3 {
		t.Fatalf("PMT %+v, %v", streams, err)
	}
	if streams[1].streamType != 0x06 || streams[1].pid != 0x101 || !hasDescriptor(streams[1].descriptors, 0x6A) ||
		hasDescriptor(streams[1].descriptors, 0x7A) || streams[2].pid != 0x102 {
		t.Errorf("PMT streams %+v", streams)
	}
	if pmt.idExt != 7 {
		t.Errorf("program_number %d", pmt.idExt)
	}
	for _, tc := range []struct {
		es   esInfo
		kind kind
		why  bool
	}{
		{esInfo{streamType: 0x03}, kindMPEG, false},
		{esInfo{streamType: 0x04}, kindMPEG, false},
		{esInfo{streamType: 0x0F}, kindADTS, false},
		{esInfo{streamType: 0x11}, kindLATM, false},
		{esInfo{streamType: 0x81}, kindAC3, false},
		{esInfo{streamType: 0x87}, kindAC3, false},
		{esInfo{streamType: 0x06, descriptors: []byte{0x6A, 0}}, kindAC3, false},
		{esInfo{streamType: 0x06, descriptors: []byte{0x0A, 4, 'e', 'n', 'g', 0, 0x7A, 0}}, kindAC3, false},
		{esInfo{streamType: 0x06, descriptors: []byte{0x7B, 0}}, 0, true},
		{esInfo{streamType: 0x1C}, 0, true},
		{esInfo{streamType: 0x1B}, 0, false},
		{esInfo{streamType: 0x06, descriptors: []byte{0x59, 0}}, 0, false},
		{esInfo{streamType: 0x06, descriptors: []byte{0x7A, 9}}, 0, false}, // A descriptor that overruns its loop.
	} {
		k, audio, why := classify(tc.es)
		if k != tc.kind || audio != (tc.kind != 0 || tc.why) || (why != "") != tc.why {
			t.Errorf("stream type %#x %x: kind %d audio %v %q", tc.es.streamType, tc.es.descriptors, k, audio, why)
		}
	}
}

func TestSectionChecks(t *testing.T) {
	good := pmtSection(1, 0x100, streamSpec{0x0F, 0x100, nil})
	for name, mutate := range map[string]func([]byte) []byte{
		"flipped payload bit": func(b []byte) []byte { b[9] ^= 0x04; return b },
		"flipped CRC bit":     func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
		"no syntax indicator": func(b []byte) []byte { b[1] &^= 0x80; return b },
		"length too long":     func(b []byte) []byte { b[2]++; return b },
		"truncated":           func(b []byte) []byte { return b[:10] },
	} {
		_, err := parseSection(mutate(bytes.Clone(good)))
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if name == "flipped payload bit" && !errors.Is(err, errSectionCRC) {
			t.Errorf("%s: %v, want a CRC mismatch", name, err)
		}
	}
	if _, err := parseSection(good); err != nil {
		t.Fatal(err)
	}
}

// TestPointerField follows clause 2.4.4.1 and 2.4.4.2: a payload that starts
// a section begins with a pointer_field, whose value is the number of bytes
// that still belong to the section before. Section data continues in packets
// without payload_unit_start_indicator.
func TestPointerField(t *testing.T) {
	pat := patSection(program{1, 0x1000})
	pmt := pmtSection(1, 0x100, streamSpec{0x0F, 0x100, nil}, streamSpec{0x03, 0x101, nil})
	var got [][]byte
	emit := func(s []byte) { got = append(got, bytes.Clone(s)) }
	var r sectionReader

	// Packet 1 starts the PMT, with pointer_field 0. It stops after 12 bytes.
	r.push(append([]byte{0}, pmt[:12]...), true, emit)
	if len(got) != 0 {
		t.Fatal("section emitted early")
	}
	// Packet 2 has pointer_field 4: four bytes finish the PMT, then a PAT,
	// then stuffing.
	rest := pmt[12:]
	payload := append([]byte{byte(len(rest))}, rest...)
	payload = append(payload, pat...)
	payload = append(payload, bytes.Repeat([]byte{0xFF}, 30)...)
	r.push(payload, true, emit)
	if len(got) != 2 || !bytes.Equal(got[0], pmt) || !bytes.Equal(got[1], pat) {
		t.Fatalf("got %d sections: %x", len(got), got)
	}

	// A pointer_field that points past the packet drops the section.
	got = nil
	r.push(append([]byte{0}, pmt[:12]...), true, emit)
	r.push([]byte{200, 1, 2, 3}, true, emit)
	r.push(pmt[12:], false, emit)
	if len(got) != 0 {
		t.Errorf("emitted %d sections after a bad pointer_field", len(got))
	}

	// A section split at any byte is reassembled, over packets without the
	// start indicator.
	for cut := 1; cut < len(pmt); cut++ {
		got = nil
		r.reset()
		r.push(append([]byte{0}, pmt[:cut]...), true, emit)
		r.push(pmt[cut:], false, emit)
		if len(got) != 1 || !bytes.Equal(got[0], pmt) {
			t.Fatalf("cut at %d: %d sections", cut, len(got))
		}
	}
}

func TestSectionLengthLimit(t *testing.T) {
	var r sectionReader
	n := 0
	// section_length 0xFFF is beyond the 1021 bytes of a PAT or PMT.
	r.push([]byte{0, 0x02, 0xBF, 0xFF, 1, 2, 3}, true, func([]byte) { n++ })
	r.push(make([]byte, 183), false, func([]byte) { n++ })
	if n != 0 || r.active {
		t.Errorf("oversized section: emitted %d, active %v", n, r.active)
	}
}

// FuzzSections feeds arbitrary payloads to the section reader and the table
// parsers.
func FuzzSections(f *testing.F) {
	f.Add(append([]byte{0}, patSection(program{1, 0x1000})...), true)
	f.Add(append([]byte{0}, pmtSection(1, 0x100, streamSpec{0x0F, 0x100, []byte{0x6A, 0}})...), true)
	f.Add([]byte{3, 1, 2, 3, 0x02, 0xB0, 0x0D}, false)
	f.Fuzz(func(t *testing.T, data []byte, start bool) {
		var r sectionReader
		emit := func(raw []byte) {
			if s, err := parseSection(raw); err == nil {
				_, _ = parsePAT(s)
				if streams, err := parsePMT(s); err == nil {
					for _, es := range streams {
						classify(es)
					}
				}
			}
		}
		for len(data) > 0 {
			n := min(len(data), 184)
			r.push(data[:n], start, emit)
			data, start = data[n:], !start
		}
	})
}
