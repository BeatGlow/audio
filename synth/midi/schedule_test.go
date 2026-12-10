package midi_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth/midi"
)

// SMF 1.0 leaves the order of one tick across tracks open. Track order is
// W: for a note on in track 1 and a program change in track 2 at one tick,
// the event lists of mido, py_midicsv, midi-file and tml.h all give the note
// on first, and the FluidSynth, TiMidity++ and SpessaSynth renders equal the
// note-first render. Note offs of earlier notes before note ons is C,
// maintainers' choice (#252), where the references split. The order inside
// one track is the file order (S, SMF 1.0).
func TestScheduleSameTickOrdering(t *testing.T) {
	type item struct {
		track  int
		status midi.Status
		d1, d2 uint8
	}
	cases := []struct {
		name   string
		tracks [][]byte
		want   []item
	}{
		{
			name: "note off in a later track precedes note on in an earlier track",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(10, 0x80, 60, 0)),
			},
			want: []item{{1, 0x80, 60, 0}, {0, 0x90, 60, 90}},
		},
		{
			name: "note on with velocity zero counts as a note off",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(10, 0x90, 60, 0)),
			},
			want: []item{{1, 0x90, 60, 0}, {0, 0x90, 60, 90}},
		},
		{
			name: "zero-length note keeps its order inside one track",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90), ev(0, 0x80, 60, 0)),
				cat(ev(10, 0x80, 60, 0)),
			},
			want: []item{{1, 0x80, 60, 0}, {0, 0x90, 60, 90}, {0, 0x80, 60, 0}},
		},
		{
			name: "zero-length note with velocity zero off keeps its order",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90), ev(0, 0x90, 60, 0)),
			},
			want: []item{{0, 0x90, 60, 90}, {0, 0x90, 60, 0}},
		},
		{
			name: "note off after a note on of another key in its track still goes first",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(10, 0x90, 62, 90), ev(0, 0x80, 60, 0)),
			},
			want: []item{{1, 0x80, 60, 0}, {0, 0x90, 60, 90}, {1, 0x90, 62, 90}},
		},
		{
			name: "controller before the note on stays before it",
			tracks: [][]byte{
				cat(ev(10, 0xB0, 64, 127), ev(0, 0x90, 60, 90)),
				cat(ev(10, 0x80, 61, 0)),
			},
			want: []item{{0, 0xB0, 64, 127}, {1, 0x80, 61, 0}, {0, 0x90, 60, 90}},
		},
		{
			name: "program change in a later track follows a note on (W)",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 100)),
				cat(ev(10, 0xC0, 40)),
			},
			want: []item{{0, 0x90, 60, 100}, {1, 0xC0, 40, 0}},
		},
		{
			name: "controller in a later track follows a note on (W)",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 100)),
				cat(ev(10, 0xB0, 7, 20), ev(0, 0x90, 62, 100)),
			},
			want: []item{{0, 0x90, 60, 100}, {1, 0xB0, 7, 20}, {1, 0x90, 62, 100}},
		},
		{
			name: "moved note off does not pass a controller ahead of the first note on",
			tracks: [][]byte{
				cat(ev(10, 0xB0, 64, 127)),
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(10, 0x80, 61, 0)),
			},
			want: []item{{0, 0xB0, 64, 127}, {2, 0x80, 61, 0}, {1, 0x90, 60, 90}},
		},
		{
			name: "moved note off takes the events of its track before it",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(10, 0xB0, 64, 127), ev(0, 0x80, 61, 0), ev(0, 0xC0, 5)),
			},
			want: []item{{1, 0xB0, 64, 127}, {1, 0x80, 61, 0}, {0, 0x90, 60, 90}, {1, 0xC0, 5, 0}},
		},
		{
			name: "note ons keep track order",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(10, 0x90, 62, 90)),
			},
			want: []item{{0, 0x90, 60, 90}, {1, 0x90, 62, 90}},
		},
		{
			name: "different ticks are not reordered",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90)),
				cat(ev(11, 0x80, 60, 0)),
			},
			want: []item{{0, 0x90, 60, 90}, {1, 0x80, 60, 0}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := [][]byte{header(1, uint16(len(tc.tracks)), 96)}
			for _, body := range tc.tracks {
				parts = append(parts, track(cat(body, eot)...))
			}
			msgs, _ := schedule(t, cat(parts...), 48000)
			var got []item
			for _, m := range msgs {
				got = append(got, item{m.Track, m.Message.Status, m.Message.Data1, m.Message.Data2})
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScheduleSysEx(t *testing.T) {
	gmOn := []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7}
	cases := []struct {
		name   string
		tracks [][]byte
		want   [][]byte // SysEx of each scheduled message in order, nil for channel messages.
	}{
		{
			name:   "F0 form is a complete message",
			tracks: [][]byte{cat(ev(0, 0xF0, 5, 0x7E, 0x7F, 0x09, 0x01, 0xF7))},
			want:   [][]byte{gmOn},
		},
		{
			name: "sysex at one tick keeps track order (W)",
			tracks: [][]byte{
				cat(ev(10, 0x90, 60, 90), ev(0, 0xF0, 2, 1, 0xF7)),
				cat(ev(10, 0xF0, 2, 2, 0xF7), ev(0, 0x90, 62, 90)),
			},
			// Track 1's sysex follows track 0's note on, as in the
			// references (see TestScheduleSameTickOrdering).
			want: [][]byte{nil, {0xF0, 1, 0xF7}, {0xF0, 2, 0xF7}, nil},
		},
		{
			name:   "escaped data bytes without status, unfinished packets and 8-bit data are dropped",
			tracks: [][]byte{cat(ev(0, 0xF7, 2, 1, 2), ev(0, 0xF0, 2, 1, 2), ev(0, 0xF0, 1, 0xF7), ev(0, 0xF7, 0), ev(0, 0xF0, 2, 0x90, 0xF7))},
			want:   [][]byte{{0xF0, 0xF7}},
		},
		// Split messages, tag S: SMF 1.0 "Sysex events" sends a long
		// message as an F0 packet without 0xF7 and F7 packets that continue
		// it, the last ending in 0xF7. MIDI 1.0 "System Exclusive": a status
		// byte other than real time ends the message.
		{
			name:   "GM System On split in two packets is joined",
			tracks: [][]byte{cat(ev(0, 0xF0, 3, 0x7E, 0x7F, 0x09), ev(5, 0xF7, 2, 0x01, 0xF7), ev(0, 0x90, 60, 90))},
			want:   [][]byte{gmOn, nil},
		},
		{
			name:   "meta events between packets do not end the message",
			tracks: [][]byte{cat(ev(0, 0xF0, 3, 0x7E, 0x7F, 0x09), ev(0, 0xFF, 0x01, 1, 'x'), ev(0, 0xF7, 2, 0x01, 0xF7))},
			want:   [][]byte{gmOn},
		},
		{
			name:   "a channel message between packets ends the message unfinished",
			tracks: [][]byte{cat(ev(0, 0xF0, 3, 0x7E, 0x7F, 0x09), ev(0, 0x90, 60, 90), ev(0, 0xF7, 2, 0x01, 0xF7))},
			want:   [][]byte{nil},
		},
		{
			name:   "a new F0 packet ends the unfinished message",
			tracks: [][]byte{cat(ev(0, 0xF0, 3, 0x7E, 0x7F, 0x09), ev(0, 0xF0, 1, 0x7E), ev(0, 0xF7, 5, 0x7F, 0x09, 0x01, 0xF7, 0x55))},
			want:   [][]byte{{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := [][]byte{header(1, uint16(len(tc.tracks)), 96)}
			for _, body := range tc.tracks {
				parts = append(parts, track(cat(body, eot)...))
			}
			msgs, _ := schedule(t, cat(parts...), 48000)
			var got [][]byte
			for _, m := range msgs {
				if m.SysEx != nil && m.Message != (midi.Message{}) {
					t.Errorf("sysex message also has a channel message: %+v", m)
				}
				got = append(got, m.SysEx)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %x, want %x", got, tc.want)
			}
		})
	}
}

// TestScheduleF7Escape checks that the bytes of an F7 escape are
// transmitted. [S] SMF 1.0 "Sysex events": the F7 form "may be used as an
// "escape" to provide for the transmission of things which would not
// otherwise be legal, including system realtime messages, song pointer or
// select", stored as "F7 <length> <all bytes to be transmitted>", and an F7
// event without a preceding F0 "should be presumed" an escape. Sysex events
// cancel running status, so a data byte before any status byte in the
// escape has nothing to repeat. The receiver rules are MIDI 1.0's (see
// Parser).
func TestScheduleF7Escape(t *testing.T) {
	gmOn := []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7}
	b := cat(header(0, 1, 96), track(cat(
		ev(0, 0x90, 60, 100),
		ev(0, 0xF7, 3, 0x90, 62, 100),                            // a note on.
		ev(0, 0xF7, 1, 0xF8),                                     // timing clock.
		ev(0, 0xF7, 3, 0xF2, 0x10, 0x01),                         // song position pointer.
		ev(0, 0xF7, 2, 62, 0),                                    // data bytes without status: nothing.
		ev(0, 0xF7, 7, 0xF8, 0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7), // clock, then a whole sysex.
		ev(0, 0xF7, 5, 0xB0, 7, 90, 11, 80),                      // a controller, then one by running status.
		eot)...))
	msgs, _ := schedule(t, b, 48000)
	want := []midi.FrameMessage{
		{Message: midi.Message{Status: 0x90, Data1: 60, Data2: 100}},
		{Message: midi.Message{Status: 0x90, Data1: 62, Data2: 100}},
		{Message: midi.Message{Status: midi.RealtimeClock}},
		{Message: midi.Message{Status: midi.SongPosition, Data1: 0x10, Data2: 0x01}},
		{Message: midi.Message{Status: midi.RealtimeClock}},
		{SysEx: gmOn},
		{Message: midi.Message{Status: 0xB0, Data1: 7, Data2: 90}},
		{Message: midi.Message{Status: 0xB0, Data1: 11, Data2: 80}},
	}
	if !reflect.DeepEqual(msgs, want) {
		t.Errorf("got %+v\nwant %+v", msgs, want)
	}
}

// The packet layout of the example in SMF 1.0, "Sysex events": an F0 packet
// of 3 bytes, after 200 ticks an F7 packet of 6 and after 100 more an F7
// packet of 4 that ends in 0xF7. The joined message is complete, and can
// take effect, only with the last packet, at tick 300.
func TestScheduleSysExSpecPackets(t *testing.T) {
	b := cat(header(0, 1, 96), track(cat(
		[]byte{0x00, 0xF0, 0x03, 0x43, 0x12, 0x00},
		[]byte{0x81, 0x48, 0xF7, 0x06, 0x43, 0x12, 0x00, 0x43, 0x12, 0x00},
		[]byte{0x64, 0xF7, 0x04, 0x43, 0x12, 0x00, 0xF7},
		eot)...))
	msgs, _ := schedule(t, b, 48000)
	want := []byte{0xF0, 0x43, 0x12, 0x00, 0x43, 0x12, 0x00, 0x43, 0x12, 0x00, 0x43, 0x12, 0x00, 0xF7}
	if len(msgs) != 1 || !reflect.DeepEqual(msgs[0].SysEx, want) {
		t.Fatalf("got %+v, want one message %x", msgs, want)
	}
	// 300 ticks at 96 per quarter note and 120 bpm is 1.5625 s.
	if msgs[0].Frame != 75000 {
		t.Errorf("frame %d, want 75000", msgs[0].Frame)
	}
}

func TestScheduleSysExFrameAndOwnership(t *testing.T) {
	b := cat(header(0, 1, 96), track(cat(
		ev(96, 0xF0, 2, 1, 0xF7),
		ev(96, 0xF0, 2, 2, 0xF7),
		eot)...))
	f := read(t, b)
	msgs, last, err := f.Schedule(48000)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{24000, 48000}; !reflect.DeepEqual(frames(msgs), want) || last != 48000 {
		t.Errorf("frames = %v, last = %d", frames(msgs), last)
	}
	msgs[0].SysEx[1] = 99
	if f.Tracks[0].Events[0].SysEx[1] != 1 {
		t.Error("scheduled sysex shares memory with the file")
	}
}

func TestScheduleFormat2(t *testing.T) {
	// Track 0: default 120 bpm, note at tick 0, ends at tick 96 (frame 500).
	// Track 1: 60 bpm, note at tick 0, ends at tick 96 (1000 frames later).
	// Track 2: no tempo event, so 120 bpm again, ends at tick 48 (250 frames).
	// Track 3 is empty and adds nothing.
	b := cat(header(2, 4, 96),
		track(cat(ev(0, 0x90, 60, 90), ev(96, 0xFF, 0x2F, 0))...),
		track(cat(tempoEv(0, 1000000), ev(0, 0x90, 62, 90), ev(96, 0xFF, 0x2F, 0))...),
		track(cat(ev(0, 0x90, 64, 90), ev(48, 0x80, 64, 0), ev(0, 0xFF, 0x2F, 0))...),
		track(),
	)
	msgs, last := schedule(t, b, 1000)
	type item struct {
		frame int64
		track int
		key   uint8
	}
	var got []item
	for _, m := range msgs {
		got = append(got, item{m.Frame, m.Track, m.Message.Data1})
	}
	want := []item{{0, 0, 60}, {500, 1, 62}, {1500, 2, 64}, {1750, 2, 64}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if last != 1750 {
		t.Errorf("last = %d, want 1750", last)
	}
}

func TestScheduleFormat2TempoDoesNotCarryOver(t *testing.T) {
	b := cat(header(2, 2, 96),
		track(cat(tempoEv(0, 1000000), ev(96, 0xFF, 0x2F, 0))...),
		track(cat(ev(96, 0x90, 60, 90), ev(0, 0xFF, 0x2F, 0))...),
	)
	msgs, last := schedule(t, b, 1000)
	// Track 0 lasts 1000 frames at 60 bpm; track 1 then runs at 120 bpm, so
	// its note at tick 96 is 500 frames in. Carried-over tempo would give 2000.
	if len(msgs) != 1 || msgs[0].Frame != 1500 || last != 1500 {
		t.Errorf("msgs = %+v, last = %d; want the note at frame 1500", msgs, last)
	}
}

func TestScheduleFormat2SameTickOrderingPerTrack(t *testing.T) {
	// Same-tick ordering is unchanged inside a track, and tracks never merge.
	b := cat(header(2, 2, 96),
		track(cat(ev(10, 0x90, 60, 90), ev(0, 0x80, 60, 0), ev(0, 0xFF, 0x2F, 0))...),
		track(cat(ev(0, 0xB0, 64, 127), ev(0, 0x90, 60, 90), ev(0, 0xFF, 0x2F, 0))...),
	)
	msgs, _ := schedule(t, b, 48000)
	var order []int
	for _, m := range msgs {
		order = append(order, m.Track)
	}
	if !reflect.DeepEqual(order, []int{0, 0, 1, 1}) {
		t.Errorf("track order = %v", order)
	}
	if msgs[2].Frame < msgs[1].Frame {
		t.Errorf("track 1 starts at frame %d before track 0 ends at %d", msgs[2].Frame, msgs[1].Frame)
	}
}

func TestScheduleFormat2SMPTE(t *testing.T) {
	// 25 fps, 40 ticks per frame: 1000 ticks are one second.
	b := cat(header(2, 2, 0xE728),
		track(cat(ev(0, 0x90, 60, 90), ev(1000, 0xFF, 0x2F, 0))...),
		track(cat(ev(0, 0x90, 62, 90), ev(0, 0xFF, 0x2F, 0))...),
	)
	msgs, last := schedule(t, b, 1000)
	if got := frames(msgs); !reflect.DeepEqual(got, []int64{0, 1000}) || last != 1000 {
		t.Errorf("frames = %v, last = %d", got, last)
	}
}

func TestScheduleFormat2Overflow(t *testing.T) {
	// At 2 Hz and the default tempo one tick is one frame, so each track
	// ends at frame 1<<62 and the second one does not fit after the first.
	end := midi.Event{Tick: 1 << 62, Meta: &midi.Meta{Type: midi.MetaEndOfTrack}}
	f := &midi.File{Format: 2, Division: midi.Division{TicksPerQuarter: 1}, Tracks: []midi.Track{
		{Events: []midi.Event{end}}, {Events: []midi.Event{end}},
	}}
	if _, _, err := f.Schedule(2); !errors.Is(err, midi.ErrFormat) {
		t.Errorf("err = %v, want ErrFormat", err)
	}
	f.Tracks = f.Tracks[:1]
	if _, last, err := f.Schedule(2); err != nil || last != 1<<62 {
		t.Errorf("one track: last = %d, err = %v", last, err)
	}
}

func TestScheduleRejectsSampleRate(t *testing.T) {
	f := &midi.File{Division: midi.Division{TicksPerQuarter: 96}, Tracks: []midi.Track{{}}}
	for _, rate := range []int{0, -48000} {
		if _, _, err := f.Schedule(rate); !errors.Is(err, midi.ErrSampleRate) {
			t.Errorf("Schedule(%d) error = %v, want ErrSampleRate", rate, err)
		}
	}
}
