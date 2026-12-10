package midi_test

import (
	"bytes"
	"errors"
	"io"
	"math/big"
	"math/rand"
	"reflect"
	"testing"
	"testing/iotest"
	"unsafe"

	"github.com/BeatGlow/audio/synth/midi"
)

func be32(v uint32) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }

func header(format, ntrks, div uint16) []byte {
	b := []byte("MThd")
	b = append(b, 0, 0, 0, 6, byte(format>>8), byte(format), byte(ntrks>>8), byte(ntrks), byte(div>>8), byte(div))
	return b
}

func chunk(typ string, body ...byte) []byte {
	return append(append([]byte(typ), be32(uint32(len(body)))...), body...)
}

func track(body ...byte) []byte { return chunk("MTrk", body...) }

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

var eot = []byte{0, 0xFF, 0x2F, 0}

func read(t *testing.T, b []byte) *midi.File {
	t.Helper()
	f, err := midi.ReadFile(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return f
}

func TestReadRunningStatus(t *testing.T) {
	f := read(t, cat(header(0, 1, 96), track(
		0, 0x90, 60, 100,
		0x10, 62, 100, // running status
		0x10, 0xC0, 5,
		0x10, 0xFF, 0x01, 1, 'x',
		0x10, 0x91, 64, 1,
		0x10, 0xF0, 1, 0xF7,
		0, 0xFF, 0x2F, 0)))
	if f.Format != 0 || f.Division.TicksPerQuarter != 96 || len(f.Tracks) != 1 {
		t.Fatalf("header = %+v", f)
	}
	ev := f.Tracks[0].Events
	want := []midi.Message{{0x90, 60, 100}, {0x90, 62, 100}, {0xC0, 5, 0}}
	for i, m := range want {
		if ev[i].Message != m || ev[i].Meta != nil || ev[i].SysEx != nil {
			t.Errorf("event %d = %+v, want %+v", i, ev[i], m)
		}
	}
	if ev[1].Tick != 0x10 || ev[2].Tick != 0x20 {
		t.Errorf("ticks = %d %d", ev[1].Tick, ev[2].Tick)
	}
	if ev[3].Meta == nil || ev[3].Meta.Type != midi.MetaText || string(ev[3].Meta.Data) != "x" {
		t.Errorf("meta = %+v", ev[3].Meta)
	}
	if ev[4].Message != (midi.Message{0x91, 64, 1}) || ev[4].Tick != 0x40 {
		t.Errorf("event 4 = %+v", ev[4])
	}
	if !bytes.Equal(ev[5].SysEx, []byte{0xF0, 0xF7}) {
		t.Errorf("sysex = %x", ev[5].SysEx)
	}
	if last := ev[len(ev)-1]; last.Meta == nil || last.Meta.Type != midi.MetaEndOfTrack {
		t.Errorf("last event = %+v", last)
	}
	bad := cat(header(0, 1, 96), track(0, 60, 100))
	if _, err := midi.ReadFile(bytes.NewReader(bad)); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("data without status: err = %v", err)
	}
}

// A data byte after a meta or SysEx event reuses the last channel status (C,
// maintainers' choice (#192)). SMF 1.0 says "Sysex events and meta
// events cancel any running status which was in effect", so this input
// does not conform; mido, py_midicsv and midi-file read the same messages
// from it.
func TestReadRunningStatusAfterMetaAndSysEx(t *testing.T) {
	f := read(t, cat(header(0, 1, 96), track(
		0x00, 0x90, 0x3C, 0x64,
		0x00, 0xFF, 0x01, 0x01, 0x78,
		0x00, 0x3E, 0x64,
		0x00, 0xF0, 0x01, 0xF7,
		0x00, 0x40, 0x64)))
	var got []midi.Message
	for _, e := range f.Tracks[0].Events {
		if e.Meta == nil && e.SysEx == nil {
			got = append(got, e.Message)
		}
	}
	want := []midi.Message{{0x90, 0x3C, 0x64}, {0x90, 0x3E, 0x64}, {0x90, 0x40, 0x64}}
	if len(got) != len(want) {
		t.Fatalf("messages = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("message %d = %v, want %v", i, got[i], want[i])
		}
	}
	// Without any earlier channel status there is nothing to reuse.
	bad := cat(header(0, 1, 96), track(0, 0xFF, 1, 0, 0, 60, 100))
	if _, err := midi.ReadFile(bytes.NewReader(bad)); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("data after meta without status: err = %v", err)
	}
}

// A file that ends inside its last track keeps the events that parsed.
func TestReadTruncatedLastTrack(t *testing.T) {
	body := []byte{0, 0x90, 60, 100, 0x10, 0x80, 60, 0, 0x10, 0x90, 62, 100}
	full := cat(header(0, 2, 96), track(0, 0xC0, 1, 0, 0xFF, 0x2F, 0), track(body...))
	// Cut inside the last note on: it is dropped, the first two events stay.
	for _, cut := range []int{1, 2} {
		f := read(t, full[:len(full)-cut])
		if len(f.Tracks) != 2 {
			t.Fatalf("cut %d: %d tracks", cut, len(f.Tracks))
		}
		if ev := f.Tracks[1].Events; len(ev) != 2 || ev[1].Message != (midi.Message{0x80, 60, 0}) || ev[1].Tick != 0x10 {
			t.Errorf("cut %d: events = %+v", cut, ev)
		}
		if len(f.Tracks[0].Events) != 2 {
			t.Errorf("cut %d: first track = %+v", cut, f.Tracks[0].Events)
		}
	}
	// Cut at an event boundary keeps every event before it.
	f := read(t, full[:len(full)-3])
	if ev := f.Tracks[1].Events; len(ev) != 2 {
		t.Errorf("boundary cut: events = %+v", ev)
	}
	// The last chunk present counts even when the header announces more.
	short := cat(header(0, 2, 96), []byte("MTrk"), be32(20), []byte{0, 0x90, 60, 100})
	if _, err := midi.ReadFile(bytes.NewReader(short)); err != nil {
		t.Errorf("last chunk present: %v", err)
	}
	// An earlier, complete chunk that is malformed stays an error.
	broken := cat(header(0, 2, 96), []byte("MTrk"), be32(4), []byte{0, 0x90, 0x80, 1}, track(body...))
	if _, err := midi.ReadFile(bytes.NewReader(broken)); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("malformed chunk: err = %v", err)
	}
}

func TestReadVLQ(t *testing.T) {
	cases := []struct {
		enc  []byte
		want int64
	}{
		{[]byte{0}, 0},
		{[]byte{0x7F}, 0x7F},
		{[]byte{0x81, 0x00}, 0x80},
		{[]byte{0xFF, 0xFF, 0xFF, 0x7F}, 0x0FFFFFFF},
	}
	for _, c := range cases {
		body := append(append([]byte{}, c.enc...), 0xFF, 0x01, 0)
		f := read(t, cat(header(0, 1, 96), track(body...)))
		if got := f.Tracks[0].Events[0].Tick; got != c.want {
			t.Errorf("vlq %x = %d, want %d", c.enc, got, c.want)
		}
	}
	long := cat(header(0, 1, 96), track(0x81, 0x80, 0x80, 0x80, 0x00, 0xFF, 0x01, 0))
	if _, err := midi.ReadFile(bytes.NewReader(long)); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("5-byte delta: err = %v", err)
	}
	// Over-long length inside a meta event.
	long = cat(header(0, 1, 96), track(0, 0xFF, 0x01, 0x80, 0x80, 0x80, 0x80, 0x00))
	if _, err := midi.ReadFile(bytes.NewReader(long)); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("5-byte length: err = %v", err)
	}
}

func TestReadSysExAndMeta(t *testing.T) {
	f := read(t, cat(header(1, 1, 480), track(
		0, 0xF0, 4, 0x7E, 0x7F, 0x09, 0xF7,
		0, 0xF7, 2, 0xF0, 0x01, // escape: raw bytes
		0, 0xF7, 0,
		5, 0xFF, 0x51, 3, 0x07, 0xA1, 0x20,
		0, 0xFF, 0x2F, 0)))
	ev := f.Tracks[0].Events
	if !bytes.Equal(ev[0].SysEx, []byte{0xF0, 0x7E, 0x7F, 0x09, 0xF7}) {
		t.Errorf("F0 = %x", ev[0].SysEx)
	}
	if !bytes.Equal(ev[1].SysEx, []byte{0xF0, 0x01}) {
		t.Errorf("F7 = %x", ev[1].SysEx)
	}
	if ev[2].SysEx == nil || len(ev[2].SysEx) != 0 {
		t.Errorf("empty F7 = %#v", ev[2].SysEx)
	}
	m := ev[3].Meta
	if m == nil || m.Type != midi.MetaTempo || !reflect.DeepEqual(m.Data, []byte{7, 0xA1, 0x20}) || ev[3].Tick != 5 {
		t.Errorf("tempo = %+v", ev[3])
	}
}

func TestReadChunks(t *testing.T) {
	trk := track(0, 0x90, 60, 1)
	// Unknown chunk before and between tracks; extended header; extra data after.
	b := cat([]byte("MThd"), be32(8), []byte{0, 1, 0, 2, 0x01, 0xE0, 0xAA, 0xBB},
		chunk("XXXX", 1, 2, 3), trk, chunk("JUNK"), trk, []byte("trailing garbage"))
	f := read(t, b)
	if len(f.Tracks) != 2 || f.Format != 1 || f.Division.TicksPerQuarter != 480 {
		t.Fatalf("file = %+v", f)
	}
	// Fewer tracks than announced is accepted.
	f = read(t, cat(header(1, 5, 96), trk))
	if len(f.Tracks) != 1 {
		t.Errorf("tracks = %d", len(f.Tracks))
	}
	f = read(t, header(1, 3, 96))
	if len(f.Tracks) != 0 {
		t.Errorf("tracks = %d", len(f.Tracks))
	}
}

func TestReadSMPTEDivision(t *testing.T) {
	f := read(t, header(0, 0, 0xE728)) // -25 fps, 40 ticks per frame
	d := f.Division
	if !d.IsSMPTE() || d.SMPTEFormat != -25 || d.TicksPerFrame != 40 || d.TicksPerQuarter != 0 {
		t.Errorf("division = %+v", d)
	}
}

func TestReadErrors(t *testing.T) {
	good := cat(header(0, 1, 96), track(0, 0x90, 60, 1, 0, 0xFF, 0x2F, 0))
	for n := 0; n < len(good); n++ {
		if n == 14 || n >= 22 {
			continue // Header only, or inside the track: accepted.
		}
		if _, err := midi.ReadFile(bytes.NewReader(good[:n])); !errors.Is(err, midi.ErrFormat) {
			t.Errorf("truncated at %d: err = %v", n, err)
		}
	}
	cases := map[string][]byte{
		"empty":         nil,
		"bad magic":     cat([]byte("RIFF"), good[4:]),
		"short header":  cat([]byte("MThd"), be32(4), []byte{0, 0, 0, 1}),
		"unknown fmt":   cat(header(3, 1, 96)),
		"bad status":    cat(header(0, 1, 96), track(0, 0xF1, 0)),
		"high data":     cat(header(0, 1, 96), track(0, 0x90, 0x80, 1)),
		"sysex overrun": cat(header(0, 1, 96), track(0, 0xF0, 9, 1)),
		"meta overrun":  cat(header(0, 1, 96), track(0, 0xFF, 1, 9)),
		"no delta data": cat(header(0, 1, 96), track(0x80)),
	}
	for name, b := range cases {
		if _, err := midi.ReadFile(bytes.NewReader(b)); !errors.Is(err, midi.ErrFormat) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func tempoEv(delta byte, us uint32) []byte {
	return []byte{delta, 0xFF, 0x51, 3, byte(us >> 16), byte(us >> 8), byte(us)}
}

func schedule(t *testing.T, b []byte, rate int) ([]midi.FrameMessage, int64) {
	t.Helper()
	msgs, last, err := read(t, b).Schedule(rate)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	return msgs, last
}

func frames(msgs []midi.FrameMessage) []int64 {
	out := make([]int64, len(msgs))
	for i, m := range msgs {
		out[i] = m.Frame
	}
	return out
}

func vl(v uint32) []byte {
	b := []byte{byte(v & 0x7F)}
	for v >>= 7; v > 0; v >>= 7 {
		b = append([]byte{byte(v&0x7F) | 0x80}, b...)
	}
	return b
}

// ev builds an event with an absolute-tick delta from the previous one.
func ev(delta uint32, body ...byte) []byte { return append(vl(delta), body...) }

func TestScheduleTempoChange(t *testing.T) {
	// 480 ticks per quarter. Default 120 bpm: tick 480 is 0.5 s. At tick 480
	// the tempo becomes 1 s per quarter: tick 960 is 1.5 s. At tick 960 it
	// becomes 250000 us: tick 1440 is 1.75 s; tick 1441 adds 1/1920 s.
	b := cat(header(0, 1, 480), track(cat(
		ev(0, 0x90, 60, 1),
		ev(480, 0x80, 60, 0),
		tempoEv(0, 1000000),
		ev(480, 0x90, 61, 1),
		tempoEv(0, 250000),
		ev(480, 0x80, 61, 0),
		ev(1, 0x90, 62, 1),
		ev(0, 0xFF, 0x2F, 0))...))
	msgs, last := schedule(t, b, 44100)
	// 1.75 s * 44100 = 77175; 1441: 1.75 + 250000/480/1e6 = 1.750520833 s -> 77197.96 -> 77197.
	if got, want := frames(msgs), []int64{0, 22050, 66150, 77175, 77197}; !reflect.DeepEqual(got, want) {
		t.Errorf("44100: frames = %v, want %v", got, want)
	}
	if last != 77197 {
		t.Errorf("44100: last = %d", last)
	}
	msgs, last = schedule(t, b, 48000)
	// 0.5 s, 1.5 s, 1.75 s, 1.750520833 s * 48000 = 84025.
	if got, want := frames(msgs), []int64{0, 24000, 72000, 84000, 84025}; !reflect.DeepEqual(got, want) {
		t.Errorf("48000: frames = %v, want %v", got, want)
	}
	if last != 84025 {
		t.Errorf("48000: last = %d", last)
	}
}

func TestScheduleFloor(t *testing.T) {
	// 96 ticks per quarter, tick 1 = 1/192 s: 229.6875 frames at 44100.
	b := cat(header(0, 1, 96), track(cat(ev(1, 0x90, 60, 1), ev(0, 0xFF, 0x2F, 0))...))
	msgs, last := schedule(t, b, 44100)
	if msgs[0].Frame != 229 || last != 229 {
		t.Errorf("frame = %d, last = %d", msgs[0].Frame, last)
	}
}

func TestScheduleMergeTracks(t *testing.T) {
	// Format 1: tempo in track 0 applies to track 1. Ties keep track order,
	// then file order.
	t0 := track(cat(
		tempoEv(0, 1000000),
		ev(96, 0x90, 1, 1),
		ev(0, 0x90, 2, 1),
		ev(0, 0xFF, 0x2F, 0))...)
	t1 := track(cat(
		ev(0, 0x91, 3, 1),
		ev(96, 0x91, 4, 1),
		ev(0, 0x91, 5, 1),
		ev(96, 0xFF, 0x2F, 0))...)
	msgs, last := schedule(t, cat(header(1, 2, 96), t0, t1), 48000)
	type tm struct {
		frame int64
		track int
		d1    uint8
	}
	var got []tm
	for _, m := range msgs {
		got = append(got, tm{m.Frame, m.Track, m.Message.Data1})
	}
	want := []tm{{0, 1, 3}, {48000, 0, 1}, {48000, 0, 2}, {48000, 1, 4}, {48000, 1, 5}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if last != 96000 {
		t.Errorf("last = %d, want 96000", last)
	}
}

func TestScheduleLastIsAnyEvent(t *testing.T) {
	b := cat(header(0, 1, 96), track(cat(ev(0, 0x90, 1, 1), ev(96, 0xFF, 0x2F, 0))...))
	msgs, last := schedule(t, b, 44100)
	if len(msgs) != 1 || last != 22050 {
		t.Errorf("msgs = %d, last = %d", len(msgs), last)
	}
	msgs, last = schedule(t, cat(header(0, 1, 96), track()), 44100)
	if len(msgs) != 0 || last != 0 {
		t.Errorf("empty: msgs = %d, last = %d", len(msgs), last)
	}
}

func TestScheduleSMPTE(t *testing.T) {
	cases := []struct {
		name string
		div  uint16
		tick uint32
		rate int
		want int64
	}{
		{"-24 x 20", 0xE814, 480, 44100, 44100},
		{"-25 x 40", 0xE728, 1000, 48000, 48000},
		{"-30 x 10", 0xE20A, 300, 48000, 48000},
		{"-30 x 10 half", 0xE20A, 150, 44100, 22050},
		// 2997 ticks at 29.97 fps x 100 = 2997*1001/3000000 s = 0.999999 s.
		{"-29 x 100", 0xE364, 2997, 44100, 44099},
		{"-29 x 100 exact", 0xE364, 3000, 48000, 48048},
	}
	for _, c := range cases {
		b := cat(header(0, 1, c.div), track(cat(ev(c.tick, 0x90, 1, 1), ev(0, 0xFF, 0x2F, 0))...))
		msgs, last := schedule(t, b, c.rate)
		if msgs[0].Frame != c.want || last != c.want {
			t.Errorf("%s: frame = %d, last = %d, want %d", c.name, msgs[0].Frame, last, c.want)
		}
	}
	// Tempo events do not affect SMPTE time.
	b := cat(header(0, 1, 0xE728), track(cat(tempoEv(0, 1000000), ev(1000, 0x90, 1, 1))...))
	if msgs, _ := schedule(t, b, 48000); msgs[0].Frame != 48000 {
		t.Errorf("tempo changed SMPTE time: %d", msgs[0].Frame)
	}
}

func TestScheduleErrors(t *testing.T) {
	trk := track(0, 0x90, 1, 1)
	for name, b := range map[string][]byte{
		"zero tpq":     cat(header(0, 1, 0), trk),
		"smpte 28 fps": cat(header(0, 1, 0xE40A), trk),
		"smpte 0 tpf":  cat(header(0, 1, 0xE700), trk),
	} {
		if _, _, err := read(t, b).Schedule(44100); !errors.Is(err, midi.ErrFormat) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f := read(t, cat(header(0, 1, 96), trk))
	for _, r := range []int{0, -1} {
		if _, _, err := f.Schedule(r); err == nil {
			t.Errorf("rate %d: no error", r)
		}
	}
}

func TestScheduleLargeTick(t *testing.T) {
	// Largest delta at the slowest tempo must not overflow.
	b := cat(header(0, 1, 1), track(cat(
		tempoEv(0, 0xFFFFFF),
		ev(0x0FFFFFFF, 0x90, 1, 1),
		ev(0x0FFFFFFF, 0x90, 2, 1),
		ev(0x0FFFFFFF, 0x90, 3, 1))...))
	msgs, _ := schedule(t, b, 48000)
	want := new(big.Int).Mul(big.NewInt(0x0FFFFFFF*0xFFFFFF), big.NewInt(48000))
	want.Quo(want, big.NewInt(1000000))
	if len(msgs) != 3 || msgs[0].Frame != want.Int64() {
		t.Errorf("frames = %v, want first %d", frames(msgs), want)
	}
}

func buildBig(n int) []byte {
	rng := rand.New(rand.NewSource(1))
	var body []byte
	for i := 0; i < n; i++ {
		switch {
		case i%500 == 0:
			body = append(body, tempoEv(byte(rng.Intn(100)), 300000+uint32(rng.Intn(400000)))...)
		case i%2 == 0:
			body = append(body, ev(uint32(rng.Intn(200)), 0x90|byte(rng.Intn(16)), byte(rng.Intn(128)), 100)...)
		default:
			body = append(body, ev(uint32(rng.Intn(200)), 0x80|byte(rng.Intn(16)), byte(rng.Intn(128)), 0)...)
		}
	}
	body = append(body, eot...)
	return cat(header(0, 1, 480), track(body...))
}

func BenchmarkReadFile(b *testing.B) {
	data := buildBig(5000)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := midi.ReadFile(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSchedule(b *testing.B) {
	f, err := midi.ReadFile(bytes.NewReader(buildBig(5000)))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, err := f.Schedule(44100); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzReadFile(f *testing.F) {
	f.Add(cat(header(0, 1, 96), track(0, 0x90, 60, 100, 0x10, 62, 100, 0, 0xFF, 0x2F, 0)))
	f.Add(cat(header(1, 2, 480), track(tempoEv(0, 500000)...), track(0, 0xF0, 2, 1, 0xF7, 0, 0xF7, 1, 5)))
	f.Add(cat(header(0, 1, 0xE728), track(0, 0xC0, 3)))
	f.Add(cat(header(2, 1, 96), chunk("XXXX", 1), track(0xFF, 0xFF, 0xFF, 0x7F, 0xFF, 1, 0)))
	f.Add(buildBig(40))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := midi.ReadFile(bytes.NewReader(data))
		if err != nil {
			if !errors.Is(err, midi.ErrFormat) {
				t.Fatalf("error does not wrap ErrFormat: %v", err)
			}
			return
		}
		for _, rate := range []int{1, 44100, 48000} {
			if _, _, err := file.Schedule(rate); err != nil && !errors.Is(err, midi.ErrFormat) {
				t.Fatalf("Schedule error does not wrap ErrFormat: %v", err)
			}
		}
	})
}

// TestReadFileReadErrors checks that a failing reader is reported as an I/O
// error, which docs/compatibility.md says must not match the format
// sentinel, while input that ends early is malformed and does.
func TestReadFileReadErrors(t *testing.T) {
	errDisk := errors.New("disk failure")
	file := cat(header(1, 2, 96), track(0, 0x90, 60, 100, 0, 0xFF, 0x2F, 0), track(0, 0xFF, 0x2F, 0))
	for _, cut := range []int{0, 6, 14, 18, 26, 30} {
		r := io.MultiReader(bytes.NewReader(file[:cut]), iotest.ErrReader(errDisk))
		_, err := midi.ReadFile(r)
		if !errors.Is(err, errDisk) || errors.Is(err, midi.ErrFormat) {
			t.Errorf("cut at %d: ReadFile error = %v, want %v and not ErrFormat", cut, err, errDisk)
		}
	}
	_, err := midi.ReadFile(bytes.NewReader(file[:10]))
	if !errors.Is(err, midi.ErrFormat) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short header: ReadFile error = %v, want ErrFormat and io.ErrUnexpectedEOF", err)
	}
}

// TestReadFileWrapsParseCause checks that a track's parse error stays in the
// error chain next to ErrFormat, so callers can inspect it.
func TestReadFileWrapsParseCause(t *testing.T) {
	// Track 0 is complete as a chunk but its note on lacks the velocity;
	// track 1 follows, so the truncation is not at the end of the input.
	file := cat(header(1, 2, 96), track(0, 0x90, 60), track(0, 0xFF, 0x2F, 0))
	_, err := midi.ReadFile(bytes.NewReader(file))
	var multi interface{ Unwrap() []error }
	if !errors.Is(err, midi.ErrFormat) || !errors.As(err, &multi) {
		t.Fatalf("ReadFile error = %v, want ErrFormat wrapped with its cause", err)
	}
	causes := multi.Unwrap()
	if len(causes) != 2 || causes[1].Error() != "truncated event" {
		t.Errorf("wrapped errors = %q, want ErrFormat and the truncated event", causes)
	}
}

// An F7 event's bytes are a copy, like those of an F0 event, not a window
// into the track chunk: here they do not sit right before the bytes of the
// meta event that follows them in the chunk.
func TestReadF7SysExIsCopied(t *testing.T) {
	f := read(t, cat(header(0, 1, 96), track(
		0x00, 0xF7, 0x01, 0xF8,
		0x00, 0xFF, 0x01, 0x01, 'x',
		0x00, 0xFF, 0x2F, 0x00)))
	ev := f.Tracks[0].Events
	sysex, text := ev[0].SysEx, ev[1].Meta.Data
	if !bytes.Equal(sysex, []byte{0xF8}) || len(text) != 1 {
		t.Fatalf("events = %+v", ev)
	}
	// In the chunk the text byte is 5 bytes after the escaped byte.
	if uintptr(unsafe.Pointer(&text[0]))-uintptr(unsafe.Pointer(&sysex[0])) == 5 {
		t.Error("the F7 bytes alias the track chunk")
	}
	empty := read(t, cat(header(0, 1, 96), track(0x00, 0xF7, 0x00, 0x00, 0xFF, 0x2F, 0x00)))
	if e := empty.Tracks[0].Events[0]; e.SysEx == nil || len(e.SysEx) != 0 {
		t.Errorf("empty F7 event SysEx = %#v, want empty and non-nil", e.SysEx)
	}
}

// Meta.Text keeps valid UTF-8, reads anything else as Latin-1 and drops
// trailing NUL bytes and spaces.
func TestMetaText(t *testing.T) {
	for _, tc := range []struct {
		data []byte
		want string
	}{
		{[]byte("Song"), "Song"},
		{[]byte("Caf\xc3\xa9"), "Café"},   // UTF-8
		{[]byte("Caf\xe9"), "Café"},       // Latin-1
		{[]byte("\xa9 1995"), "© 1995"},   // Latin-1
		{[]byte("Name \x00\x00"), "Name"}, // trailing NUL and space
		{[]byte("Na me  "), "Na me"},      // inner space kept
		{[]byte("\x00Name"), "\x00Name"},  // leading NUL kept
		{nil, ""},
	} {
		if got := (midi.Meta{Type: midi.MetaText, Data: tc.data}).Text(); got != tc.want {
			t.Errorf("Text(%q) = %q, want %q", tc.data, got, tc.want)
		}
	}
}
