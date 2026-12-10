package midi_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/synth/midi"
)

// meta returns a meta event whose Data is never nil, as ReadFile returns it.
func meta(tick int64, typ midi.MetaType, data ...byte) midi.Event {
	if data == nil {
		data = []byte{}
	}
	return midi.Event{Tick: tick, Meta: &midi.Meta{Type: typ, Data: data}}
}

func msgEv(tick int64, m midi.Message) midi.Event { return midi.Event{Tick: tick, Message: m} }

func sysexEv(tick int64, data ...byte) midi.Event { return midi.Event{Tick: tick, SysEx: data} }

func eotAt(tick int64) midi.Event { return meta(tick, midi.MetaEndOfTrack) }

func write(t *testing.T, f *midi.File, o midi.WriteOptions) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := midi.WriteFile(&buf, f, o); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return buf.Bytes()
}

func TestWriteFileRoundTrip(t *testing.T) {
	big := bytes.Repeat([]byte{0x55}, 300)
	cases := []struct {
		name string
		f    *midi.File
	}{
		{"format 0", &midi.File{Format: 0, Division: midi.Division{TicksPerQuarter: 480}, Tracks: []midi.Track{{Events: []midi.Event{
			meta(0, midi.MetaTempo, 7, 0xA1, 0x20),
			msgEv(0, midi.NewProgramChange(0, 5)),
			msgEv(0, midi.NewNoteOn(0, 60, 100)),
			msgEv(480, midi.NewNoteOff(0, 60, 64)),
			eotAt(480),
		}}}}},
		{"format 1 with all channel messages", &midi.File{Format: 1, Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{
			{Events: []midi.Event{meta(0, midi.MetaTrackName, 'a', 'b'), meta(0, midi.MetaTimeSignature, 4, 2, 24, 8), eotAt(0)}},
			{Events: []midi.Event{
				msgEv(0, midi.NewNoteOn(1, 60, 100)), msgEv(10, midi.NewPolyPressure(1, 60, 7)),
				msgEv(20, midi.NewControlChange(1, 7, 90)), msgEv(20, midi.NewProgramChange(1, 3)),
				msgEv(30, midi.NewChannelPressure(1, 50)), msgEv(40, midi.NewPitchBend(1, 12345)),
				msgEv(50, midi.NewNoteOff(1, 60, 0)), eotAt(60),
			}},
		}}},
		{"format 2 two sequences", &midi.File{Format: 2, Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{
			{Events: []midi.Event{msgEv(0, midi.NewNoteOn(0, 60, 100)), eotAt(96)}},
			{Events: []midi.Event{meta(0, midi.MetaTempo, 3, 0x0D, 0x40), msgEv(0, midi.NewNoteOn(0, 62, 100)), eotAt(48)}},
		}}},
		{"sysex in both forms", &midi.File{Format: 0, Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{{Events: []midi.Event{
			sysexEv(0, 0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7),
			sysexEv(1, 0xF0, 0x01, 0x02), // packet continued in the next event.
			sysexEv(2, 0x03, 0xF7),       // F7 escape form.
			sysexEv(3, 0xF0),             // F0 with no data.
			sysexEv(4, []byte{}...),      // empty, non-nil.
			sysexEv(5, append([]byte{0xF0}, big...)...),
			eotAt(5),
		}}}}},
		{"large delta and meta data", &midi.File{Format: 0, Division: midi.Division{TicksPerQuarter: 1}, Tracks: []midi.Track{{Events: []midi.Event{
			meta(0x0FFFFFFF, midi.MetaText, big...),
			meta(0x0FFFFFFF+0x0FFFFFFF, 0x7F),
			eotAt(0x0FFFFFFF + 0x0FFFFFFF),
		}}}}},
		{"SMPTE division", &midi.File{Format: 1, Division: midi.Division{SMPTEFormat: -25, TicksPerFrame: 40}, Tracks: []midi.Track{{Events: []midi.Event{
			msgEv(0, midi.NewNoteOn(0, 1, 1)), eotAt(0),
		}}}}},
		{"no tracks", &midi.File{Format: 1, Division: midi.Division{TicksPerQuarter: 24}}},
	}
	for _, tc := range cases {
		for _, running := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "", true: " running status"}[running], func(t *testing.T) {
				got := read(t, write(t, tc.f, midi.WriteOptions{RunningStatus: running}))
				if tc.f.Tracks == nil {
					tc.f.Tracks = got.Tracks // nil and empty are the same here.
				}
				if !reflect.DeepEqual(got, tc.f) {
					t.Errorf("round trip changed the file:\ngot  %+v\nwant %+v", got, tc.f)
				}
			})
		}
	}
}

func TestWriteFileExactBytes(t *testing.T) {
	f := &midi.File{Format: 0, Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{{Events: []midi.Event{
		meta(0, midi.MetaTempo, 7, 0xA1, 0x20),
		msgEv(0, midi.NewNoteOn(0, 60, 100)),
		msgEv(128, midi.NewNoteOn(0, 60, 0)),
		sysexEv(128, 0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7),
		sysexEv(129, 0x01, 0x02),
		msgEv(129, midi.NewNoteOn(0, 62, 100)),
		msgEv(130, midi.NewNoteOn(0, 62, 0)),
	}}}}
	body := func(parts ...[]byte) []byte { return cat(header(0, 1, 96), track(cat(parts...)...)) }
	cases := []struct {
		name    string
		running bool
		want    []byte
	}{
		{"plain", false, body(
			[]byte{0, 0xFF, 0x51, 3, 7, 0xA1, 0x20},
			[]byte{0, 0x90, 60, 100},
			[]byte{0x81, 0x00, 0x90, 60, 0},
			[]byte{0, 0xF0, 5, 0x7E, 0x7F, 0x09, 0x01, 0xF7},
			[]byte{1, 0xF7, 2, 1, 2},
			[]byte{0, 0x90, 62, 100},
			[]byte{1, 0x90, 62, 0},
			eot)},
		{"running status", true, body(
			[]byte{0, 0xFF, 0x51, 3, 7, 0xA1, 0x20},
			[]byte{0, 0x90, 60, 100},
			[]byte{0x81, 0x00, 60, 0}, // The tempo event came before the first note.
			[]byte{0, 0xF0, 5, 0x7E, 0x7F, 0x09, 0x01, 0xF7},
			[]byte{1, 0xF7, 2, 1, 2},
			[]byte{0, 0x90, 62, 100}, // Status again after the sysex events.
			[]byte{1, 62, 0},
			eot)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := write(t, f, midi.WriteOptions{RunningStatus: tc.running})
			if !bytes.Equal(got, tc.want) {
				t.Errorf("got  %x\nwant %x", got, tc.want)
			}
		})
	}
	if plain := write(t, f, midi.WriteOptions{}); !bytes.Equal(plain, write(t, f, midi.WriteOptions{})) {
		t.Error("output is not deterministic")
	}
	var buf bytes.Buffer
	if err := midi.WriteFile(&buf, f, midi.WriteOptions{}); err != nil || !bytes.Equal(buf.Bytes(), cases[0].want) {
		t.Errorf("WriteFile differs from the default options: %v", err)
	}
}

func TestWriteFileAddsEndOfTrack(t *testing.T) {
	f := &midi.File{Format: 1, Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{
		{Events: []midi.Event{msgEv(0, midi.NewNoteOn(0, 60, 100)), msgEv(7, midi.NewNoteOff(0, 60, 0))}},
		{},
	}}
	got := read(t, write(t, f, midi.WriteOptions{}))
	if n := len(got.Tracks[0].Events); n != 3 || got.Tracks[0].Events[2].Tick != 7 || got.Tracks[0].Events[2].Meta.Type != midi.MetaEndOfTrack {
		t.Errorf("track 0 = %+v", got.Tracks[0].Events)
	}
	if ev := got.Tracks[1].Events; len(ev) != 1 || ev[0].Tick != 0 || ev[0].Meta.Type != midi.MetaEndOfTrack {
		t.Errorf("empty track = %+v", ev)
	}
}

func TestWriteFileErrors(t *testing.T) {
	div := midi.Division{TicksPerQuarter: 96}
	one := func(ev ...midi.Event) *midi.File {
		return &midi.File{Division: div, Tracks: []midi.Track{{Events: ev}}}
	}
	cases := []struct {
		name string
		f    *midi.File
		want string
	}{
		{"format 3", &midi.File{Format: 3, Division: div}, "format 3"},
		{"ticks per quarter with top bit", &midi.File{Division: midi.Division{TicksPerQuarter: 0x8000}}, "ticks per quarter"},
		{"zero ticks per quarter", &midi.File{Division: midi.Division{}}, "zero ticks per quarter"},
		{"undefined SMPTE rate", &midi.File{Division: midi.Division{SMPTEFormat: -7, TicksPerFrame: 40}}, "SMPTE frame rate"},
		{"zero ticks per frame", &midi.File{Division: midi.Division{SMPTEFormat: -25}}, "zero ticks per frame"},
		{"positive SMPTE", &midi.File{Division: midi.Division{SMPTEFormat: 25, TicksPerFrame: 1}}, "SMPTE"},
		{"SMPTE with ticks per quarter", &midi.File{Division: midi.Division{SMPTEFormat: -25, TicksPerQuarter: 1}}, "SMPTE"},
		{"ticks per frame without SMPTE", &midi.File{Division: midi.Division{TicksPerQuarter: 1, TicksPerFrame: 1}}, "ticks per frame"},
		{"ticks go back", one(msgEv(10, midi.NewNoteOn(0, 1, 1)), msgEv(9, midi.NewNoteOff(0, 1, 0))), "before tick"},
		{"negative tick", one(msgEv(-1, midi.NewNoteOn(0, 1, 1))), "before tick"},
		{"delta too large", one(msgEv(0x10000000, midi.NewNoteOn(0, 1, 1))), "ticks after"},
		{"meta and sysex", one(midi.Event{Meta: &midi.Meta{Type: 1}, SysEx: []byte{0xF0, 0xF7}}), "both"},
		{"end of track in the middle", one(eotAt(0), msgEv(0, midi.NewNoteOn(0, 1, 1))), "not the last"},
		{"system message in a track", one(msgEv(0, midi.Message{Status: midi.RealtimeClock})), "not a channel message"},
		{"empty event", one(midi.Event{}), "not a channel message"},
		{"data byte above 0x7F", one(msgEv(0, midi.Message{Status: 0x90, Data1: 0x80})), "not a channel message"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := midi.WriteFile(&buf, tc.f, midi.WriteOptions{})
			if !errors.Is(err, midi.ErrFormat) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want ErrFormat containing %q", err, tc.want)
			}
		})
	}
	tooMany := &midi.File{Division: div, Tracks: make([]midi.Track, 65536)}
	if err := midi.WriteFile(&bytes.Buffer{}, tooMany, midi.WriteOptions{}); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("65536 tracks: err = %v, want ErrFormat", err)
	}
}

type failWriter struct{ after int }

var errDiskFull = errors.New("disk full")

func (w *failWriter) Write(p []byte) (int, error) {
	if w.after <= 0 {
		return 0, errDiskFull
	}
	w.after--
	return len(p), nil
}

func TestWriteFilePropagatesWriterErrors(t *testing.T) {
	f := &midi.File{Format: 1, Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{{}, {}}}
	for after := range 5 {
		err := midi.WriteFile(&failWriter{after}, f, midi.WriteOptions{})
		if !errors.Is(err, errDiskFull) || errors.Is(err, midi.ErrFormat) {
			t.Errorf("after %d writes: err = %v, want the writer's error and not ErrFormat", after, err)
		}
	}
}

// normalized returns f with an end of track event on every track, which
// WriteFile adds when missing.
func normalized(f *midi.File) *midi.File {
	g := *f
	if len(f.Tracks) == 0 {
		return &g
	}
	g.Tracks = make([]midi.Track, len(f.Tracks))
	for i, tr := range f.Tracks {
		ev := append([]midi.Event(nil), tr.Events...)
		if n := len(ev); n == 0 || ev[n-1].Meta == nil || ev[n-1].Meta.Type != midi.MetaEndOfTrack {
			var tick int64
			if n > 0 {
				tick = ev[n-1].Tick
			}
			ev = append(ev, eotAt(tick))
		}
		g.Tracks[i].Events = ev
	}
	return &g
}

func FuzzWriteRoundTrip(f *testing.F) {
	f.Add(cat(header(0, 1, 96), track(0, 0x90, 60, 100, 0x10, 62, 100, 0, 0xFF, 0x2F, 0)))
	f.Add(cat(header(1, 2, 480), track(tempoEv(0, 500000)...), track(0, 0xF0, 2, 1, 0xF7, 0, 0xF7, 1, 5)))
	f.Add(cat(header(0, 1, 0xE728), track(0, 0xC0, 3)))
	f.Add(cat(header(2, 1, 96), chunk("XXXX", 1), track(0xFF, 0xFF, 0xFF, 0x7F, 0xFF, 1, 0)))
	f.Add(cat(header(0, 1, 96), track(0, 0x90, 60, 100, 0, 0xFF, 0x01, 0, 0, 61, 100, 0, 0xF0, 0)))
	f.Add(buildBig(40))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := midi.ReadFile(bytes.NewReader(data))
		if err != nil {
			return
		}
		want := normalized(file)
		for _, running := range []bool{false, true} {
			var buf bytes.Buffer
			if err := midi.WriteFile(&buf, file, midi.WriteOptions{RunningStatus: running}); err != nil {
				t.Fatalf("WriteFile of a file ReadFile accepted: %v", err)
			}
			got, err := midi.ReadFile(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("ReadFile of WriteFile output: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("running=%v: round trip changed the file:\ngot  %+v\nwant %+v", running, got, want)
			}
		}
	})
}
