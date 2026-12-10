package midi_test

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/synth/midi"
)

// fixtureDir holds the hand-written MIDI fixtures. Its README.md states the
// header of each file and lists its events with ticks and with frames at
// 48 kHz, computed there from the tempo map with exact fractions.
const fixtureDir = "../../testdata/midi"

// readmeRow is one row of a fixture's event table in the README.
type readmeRow struct {
	tick, frame int64
	event       string
	track       int
}

// readmeTables returns the event table rows of every "### name" section of
// the fixture README.
func readmeTables(t *testing.T) map[string][]readmeRow {
	t.Helper()
	f, err := os.Open(fixtureDir + "/README.md")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	tables := make(map[string][]readmeRow)
	row := regexp.MustCompile(`^\|(\d+)\|[0-9.]+\|(\d+)\|(.*) \(track (\d+)\)\|$`)
	var name string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if s, ok := strings.CutPrefix(line, "### "); ok {
			name = s
			continue
		}
		m := row.FindStringSubmatch(line)
		if m == nil || name == "" {
			continue
		}
		tick, _ := strconv.ParseInt(m[1], 10, 64)
		frame, _ := strconv.ParseInt(m[2], 10, 64)
		track, _ := strconv.Atoi(m[4])
		tables[name] = append(tables[name], readmeRow{tick, frame, m[3], track})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return tables
}

var (
	reNoteOn     = regexp.MustCompile(`^note on ch(\d+) key (\d+) \S+ vel (\d+)$`)
	reNoteOffVel = regexp.MustCompile(`^note off \(on vel 0\) ch(\d+) key (\d+) \S+ vel 0$`)
	reNoteOff    = regexp.MustCompile(`^note off ch(\d+) key (\d+) \S+ vel (\d+)$`)
	reProgram    = regexp.MustCompile(`^program change ch(\d+) program (\d+)$`)
	reControl    = regexp.MustCompile(`^control change ch(\d+) CC (\d+) \(.*\) value (\d+)$`)
	reBend       = regexp.MustCompile(`^pitch bend ch(\d+) value (\d+)$`)
	reSysEx      = regexp.MustCompile(`^sysex .*?((?:F0)(?: [0-9A-F]{2})* F7)$`)
	reEscape     = regexp.MustCompile(`^sysex escape F7 [0-9A-F]{2} ([0-9A-F]{2})\b`)
	reTempo      = regexp.MustCompile(`^tempo (\d+) us per quarter$`)
	reMetaText   = regexp.MustCompile(`^(track name|copyright|text|marker) "(.*)"$`)
	reSeqSpec    = regexp.MustCompile(`^sequencer-specific FF 7F ([0-9A-F]{2}(?: [0-9A-F]{2})*)$`)
)

func atoi8(s string) uint8 { v, _ := strconv.Atoi(s); return uint8(v) }

func hexBytes(s string) []byte {
	b, _ := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	return b
}

// scheduled renders a scheduled message, or a README channel or system
// exclusive event, as text for comparison.
func scheduled(track int, frame int64, m midi.Message, sysex []byte) string {
	if sysex != nil {
		return fmt.Sprintf("%d track %d sysex % X", frame, track, sysex)
	}
	return fmt.Sprintf("%d track %d %02X %02X %02X", frame, track, m.Status, m.Data1, m.Data2)
}

// expectedEvent turns a README row into the scheduled message it states, or
// into the meta event it states.
func expectedEvent(r readmeRow) (msg string, meta *midi.Meta, ok bool) {
	ch := func(s string) midi.Status { return midi.Status(atoi8(s) & 0x0F) }
	e := r.event
	if m := reNoteOn.FindStringSubmatch(e); m != nil {
		return scheduled(r.track, r.frame, midi.Message{Status: 0x90 | ch(m[1]), Data1: atoi8(m[2]), Data2: atoi8(m[3])}, nil), nil, true
	}
	if m := reNoteOffVel.FindStringSubmatch(e); m != nil {
		return scheduled(r.track, r.frame, midi.Message{Status: 0x90 | ch(m[1]), Data1: atoi8(m[2])}, nil), nil, true
	}
	if m := reNoteOff.FindStringSubmatch(e); m != nil {
		return scheduled(r.track, r.frame, midi.Message{Status: 0x80 | ch(m[1]), Data1: atoi8(m[2]), Data2: atoi8(m[3])}, nil), nil, true
	}
	if m := reProgram.FindStringSubmatch(e); m != nil {
		return scheduled(r.track, r.frame, midi.Message{Status: 0xC0 | ch(m[1]), Data1: atoi8(m[2])}, nil), nil, true
	}
	if m := reControl.FindStringSubmatch(e); m != nil {
		return scheduled(r.track, r.frame, midi.Message{Status: 0xB0 | ch(m[1]), Data1: atoi8(m[2]), Data2: atoi8(m[3])}, nil), nil, true
	}
	if m := reBend.FindStringSubmatch(e); m != nil {
		v, _ := strconv.Atoi(m[2])
		return scheduled(r.track, r.frame, midi.Message{Status: 0xE0 | ch(m[1]), Data1: uint8(v & 0x7F), Data2: uint8(v >> 7)}, nil), nil, true
	}
	if m := reEscape.FindStringSubmatch(e); m != nil {
		// A one-byte escape of a system realtime status (SMF 1.0 "Sysex
		// events"): the receiver gets that message.
		return scheduled(r.track, r.frame, midi.Message{Status: midi.Status(hexBytes(m[1])[0])}, nil), nil, true
	}
	if m := reSysEx.FindStringSubmatch(e); m != nil {
		return scheduled(r.track, r.frame, midi.Message{}, hexBytes(m[1])), nil, true
	}
	if m := reTempo.FindStringSubmatch(e); m != nil {
		v, _ := strconv.Atoi(m[1])
		return "", &midi.Meta{Type: midi.MetaTempo, Data: []byte{byte(v >> 16), byte(v >> 8), byte(v)}}, true
	}
	if m := reMetaText.FindStringSubmatch(e); m != nil {
		typ := map[string]midi.MetaType{"text": midi.MetaText, "copyright": midi.MetaCopyright, "track name": midi.MetaTrackName, "marker": 0x06}[m[1]]
		return "", &midi.Meta{Type: typ, Data: []byte(m[2])}, true
	}
	if m := reSeqSpec.FindStringSubmatch(e); m != nil {
		b := hexBytes(m[1])
		return "", &midi.Meta{Type: 0x7F, Data: b[1:]}, true // b[0] is the length.
	}
	if e == "end of track" {
		return "", &midi.Meta{Type: midi.MetaEndOfTrack, Data: []byte{}}, true
	}
	return "", nil, false
}

// TestFixturesMatchREADME checks each hand-written Standard MIDI File against the facts
// testdata/midi/README.md states for it: the header, the meta events at
// their ticks, every channel and system exclusive message at its 48 kHz
// frame, and the frame where the song ends. Messages at one frame are
// compared as a set, as the README orders some ticks by track.
func TestFixturesMatchREADME(t *testing.T) {
	tables := readmeTables(t)
	cases := []struct {
		name     string
		format   midi.FileFormat
		division midi.Division
		tracks   int
		end      int64 // Frame of the last event at 48 kHz, from the README.
	}{
		// "Both tracks end at tick 768": 768 ticks at 600000 us per 96 ticks.
		{"drums-format1.mid", 1, midi.Division{TicksPerQuarter: 96}, 2, 230400},
		{"metadata-format1.mid", 1, midi.Division{TicksPerQuarter: 480}, 2, 96000},
		{"pan-sweep-format0.mid", 0, midi.Division{TicksPerQuarter: 480}, 1, 84000},
		{"pitch-bend-format0.mid", 0, midi.Division{TicksPerQuarter: 480}, 1, 192000},
		{"repeated-notes-format1.mid", 1, midi.Division{TicksPerQuarter: 480}, 3, 288000},
		{"scale-format0.mid", 0, midi.Division{TicksPerQuarter: 480}, 1, 192000},
		{"sequences-format2.mid", 2, midi.Division{TicksPerQuarter: 480}, 2, 224000},
		{"smpte-25.mid", 0, midi.Division{SMPTEFormat: -25, TicksPerFrame: 40}, 1, 96000},
		{"sustain-sostenuto-format0.mid", 0, midi.Division{TicksPerQuarter: 480}, 1, 168000},
		{"sysex-gm-reset-format0.mid", 0, midi.Division{TicksPerQuarter: 480}, 1, 120000},
		// "Both tracks end at tick 5040", frame 264000 in its table.
		{"tempo-change-format1.mid", 1, midi.Division{TicksPerQuarter: 480}, 2, 264000},
		{"volume-expression-format0.mid", 0, midi.Division{TicksPerQuarter: 480}, 1, 192000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := tables[tc.name]
			if len(rows) == 0 {
				t.Fatal("no event table in the README")
			}
			data, err := os.ReadFile(fixtureDir + "/" + tc.name)
			if err != nil {
				t.Fatal(err)
			}
			f, err := midi.ReadFile(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if f.Format != tc.format || f.Division != tc.division || len(f.Tracks) != tc.tracks {
				t.Errorf("header = format %d, %+v, %d tracks; want format %d, %+v, %d tracks",
					f.Format, f.Division, len(f.Tracks), tc.format, tc.division, tc.tracks)
			}
			var want []string
			for _, r := range rows {
				msg, meta, ok := expectedEvent(r)
				if !ok {
					t.Errorf("README row %q is not understood", r.event)
					continue
				}
				if msg != "" {
					want = append(want, msg)
					continue
				}
				if r.track >= len(f.Tracks) || !slices.ContainsFunc(f.Tracks[r.track].Events, func(e midi.Event) bool {
					return e.Tick == r.tick && e.Meta != nil && e.Meta.Type == meta.Type && bytes.Equal(e.Meta.Data, meta.Data)
				}) {
					t.Errorf("track %d has no %s at tick %d", r.track, r.event, r.tick)
				}
			}
			msgs, end, err := f.Schedule(48000)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(msgs))
			for _, m := range msgs {
				got = append(got, scheduled(m.Track, m.Frame, m.Message, m.SysEx))
			}
			// Frames ascend in both lists; sort each frame's messages.
			byFrame := func(s []string) []string {
				s = slices.Clone(s)
				slices.SortStableFunc(s, func(a, b string) int {
					fa, _ := strconv.ParseInt(strings.Fields(a)[0], 10, 64)
					fb, _ := strconv.ParseInt(strings.Fields(b)[0], 10, 64)
					if fa != fb {
						return int(fa - fb)
					}
					return strings.Compare(a, b)
				})
				return s
			}
			if g, w := byFrame(got), byFrame(want); !slices.Equal(g, w) {
				t.Errorf("scheduled messages differ from the README\n got: %q\nwant: %q", g, w)
			}
			if end != tc.end {
				t.Errorf("end frame = %d, want %d", end, tc.end)
			}
		})
	}
}
