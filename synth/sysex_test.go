package synth

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/midi"
)

var (
	sxGMOn   = []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7}
	sxGM2On  = []byte{0xF0, 0x7E, 0x7F, 0x09, 0x03, 0xF7}
	sxGMOff  = []byte{0xF0, 0x7E, 0x7F, 0x09, 0x02, 0xF7}
	sxGSRst  = []byte{0xF0, 0x41, 0x10, 0x42, 0x12, 0x40, 0x00, 0x7F, 0x00, 0x41, 0xF7}
	sxXGOn   = []byte{0xF0, 0x43, 0x10, 0x4C, 0x00, 0x00, 0x7E, 0x00, 0xF7}
	sxMaster = []byte{0xF0, 0x7F, 0x7F, 0x04, 0x01, 0x00, 0x40, 0xF7} // Master volume: not a reset.
)

// withDevice returns a copy of a message with byte 2 replaced.
func withDevice(sx []byte, id byte) []byte {
	out := append([]byte(nil), sx...)
	out[2] = id
	return out
}

// dirty moves every channel away from its defaults and starts notes on
// channels 0 and 9.
func dirty(s *Renderer[float32], e *recEngine) {
	msgs := []midi.Message{noteOn(0, 60), noteOn(0, 64), cc(0, 64, 127), noteOff(0, 64), noteOn(9, 38)}
	for ch := range uint8(16) {
		msgs = append(msgs,
			cc(ch, 7, 20), cc(ch, 10, 0), cc(ch, 11, 30), cc(ch, 1, 50), bend(ch, 12000),
			cc(ch, 101, 0), cc(ch, 100, 0), cc(ch, 6, 12), midi.NewProgramChange(ch, 40+ch))
	}
	run(s, e, msgs...)
}

// readFrames renders n frames.
func readFrames(t *testing.T, s *Renderer[float32], n int) {
	t.Helper()
	if _, err := s.ReadFrames(audio.NewBuffer[float32](2, n)); err != nil {
		t.Fatal(err)
	}
}

func TestSysExResetReturnsChannelsToPowerOn(t *testing.T) {
	cases := []struct {
		name string
		sx   []byte
	}{
		{"GM System On", sxGMOn},
		{"GM System On device 0", withDevice(sxGMOn, 0)},
		{"GM System On device 17", withDevice(sxGMOn, 17)},
		{"GM2 System On", sxGM2On},
		{"GS Reset", sxGSRst},
		{"GS Reset device 0x7F", withDevice(sxGSRst, 0x7F)},
		{"XG System On", sxXGOn},
		{"XG System On device 5", withDevice(sxXGOn, 0x15)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			dirty(s, e)
			e.calls = nil
			if err := s.ScheduleSysEx(0, tc.sx); err != nil {
				t.Fatal(err)
			}
			readFrames(t, s, 10)

			for ch := range uint8(16) {
				if got := countCalls(e.calls, fmt.Sprintf("sound-off %d", ch)); got != 1 {
					t.Errorf("channel %d: %d sound-off calls", ch, got)
				}
				if got := countCalls(e.calls, fmt.Sprintf("program %d 0", ch)); got != 1 {
					t.Errorf("channel %d: %d program 0 calls", ch, got)
				}
				if e.params[ch] != defaultChannelParams {
					t.Errorf("channel %d params = %+v, want defaults", ch, e.params[ch])
				}
			}
			// The state is the power-on state: a bend of full scale reaches
			// 2 semitones and the sustain pedal is up, whatever was set before.
			e.calls = nil
			run(s, e, bend(0, 16383), cc(0, 123, 0), noteOn(0, 60), noteOff(0, 60))
			if e.params[0].bend != 2 {
				t.Errorf("bend after reset = %v semitones, want the default range of 2", e.params[0].bend)
			}
			if got := countCalls(e.calls, "off 0 60"); got != 1 {
				t.Errorf("note off after reset: %v; the sustain pedal should be up", e.calls)
			}
		})
	}
}

func TestSysExResetDropsHeldNotesAndPedals(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e, cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60)) // Note held by sustain.
	e.calls = nil
	if err := s.ScheduleSysEx(0, sxGMOn); err != nil {
		t.Fatal(err)
	}
	readFrames(t, s, 1)
	e.calls = nil
	run(s, e, cc(0, 64, 0)) // Releasing the pedal now has nothing to release.
	if got := countCalls(e.calls, "off 0 60"); got != 0 {
		t.Errorf("pedal release after reset sent %v", e.calls)
	}
}

func TestSysExIgnored(t *testing.T) {
	cases := []struct {
		name string
		sx   []byte
	}{
		{"GM System Off", sxGMOff},
		{"master volume", sxMaster},
		{"empty", []byte{0xF0, 0xF7}},
		{"GM On with a wrong sub-ID", []byte{0xF0, 0x7E, 0x7F, 0x09, 0x04, 0xF7}},
		{"GM On with a wrong sub-ID 1", []byte{0xF0, 0x7E, 0x7F, 0x08, 0x01, 0xF7}},
		{"GM On with trailing data", []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0x00, 0xF7}},
		{"GS Reset with a bad checksum", []byte{0xF0, 0x41, 0x10, 0x42, 0x12, 0x40, 0x00, 0x7F, 0x00, 0x40, 0xF7}},
		{"GS data set elsewhere", []byte{0xF0, 0x41, 0x10, 0x42, 0x12, 0x40, 0x01, 0x30, 0x00, 0x0F, 0xF7}},
		{"XG with the receive nibble not 1", withDevice(sxXGOn, 0x20)},
		{"XG parameter change", []byte{0xF0, 0x43, 0x10, 0x4C, 0x08, 0x00, 0x07, 0x40, 0xF7}},
		{"other manufacturer", []byte{0xF0, 0x42, 0x10, 0x42, 0x12, 0x40, 0x00, 0x7F, 0x00, 0x41, 0xF7}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			dirty(s, e)
			before := e.params
			e.calls = nil
			if err := s.ScheduleSysEx(0, tc.sx); err != nil {
				t.Fatal(err)
			}
			readFrames(t, s, 10)
			if len(e.calls) != 0 {
				t.Errorf("engine calls: %v", e.calls)
			}
			if e.params != before {
				t.Error("channel parameters changed")
			}
		})
	}
}

func TestSysExOrderedWithChannelMessages(t *testing.T) {
	s, e := newRecSynth(t)
	steps := []struct {
		frame int64
		msg   *midi.Message
		sx    []byte
	}{
		{10, &midi.Message{Status: 0xC0, Data1: 7}, nil},
		{10, nil, sxGMOn},
		{10, &midi.Message{Status: 0xC0, Data1: 9}, nil},
		{20, &midi.Message{Status: 0x90, Data1: 60, Data2: 90}, nil},
		{20, nil, sxXGOn},
		{20, &midi.Message{Status: 0x90, Data1: 62, Data2: 90}, nil},
	}
	for _, st := range steps {
		var err error
		if st.sx != nil {
			err = s.ScheduleSysEx(st.frame, st.sx)
		} else {
			err = s.Schedule(st.frame, *st.msg)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	e.calls = nil
	readFrames(t, s, 30)

	// Events at one frame apply in scheduling order; the reset cuts the
	// notes that were started before it and the later note on survives.
	var seq []string
	for _, c := range e.calls {
		switch c {
		case "program 0 7", "program 0 0", "program 0 9", "on 0 60 90", "on 0 62 90", "sound-off 0":
			seq = append(seq, c)
		}
	}
	want := []string{"program 0 7", "sound-off 0", "program 0 0", "program 0 9", "on 0 60 90", "sound-off 0", "program 0 0", "on 0 62 90"}
	if fmt.Sprint(seq) != fmt.Sprint(want) {
		t.Errorf("sequence = %q\nwant      %q", seq, want)
	}
}

func TestSysExResetKeepsFramePosition(t *testing.T) {
	s, e := newRecSynth(t)
	readFrames(t, s, 100)
	if err := s.ScheduleSysEx(150, sxGMOn); err != nil {
		t.Fatal(err)
	}
	if err := s.Schedule(160, noteOn(0, 60)); err != nil {
		t.Fatal(err)
	}
	e.calls = nil
	readFrames(t, s, 49) // Frames 100 to 148.
	if len(e.calls) != 0 {
		t.Fatalf("reset applied early: %v", e.calls)
	}
	readFrames(t, s, 2) // Frames 149 and 150.
	if countCalls(e.calls, "sound-off 0") != 1 {
		t.Fatalf("reset not applied at frame 150: %v", e.calls)
	}
	// A message before the current position is still rejected: the reset
	// did not rewind the synth to frame zero.
	if err := s.Schedule(120, noteOn(0, 61)); err == nil {
		t.Error("frame before the current position accepted after a reset")
	}
	readFrames(t, s, 20)
	if countCalls(e.calls, "on 0 60 100") != 1 {
		t.Errorf("note after the reset lost: %v", e.calls)
	}
}

func TestScheduleSysExFrameRules(t *testing.T) {
	s, _ := newRecSynth(t)
	if err := s.Schedule(100, noteOn(0, 60)); err != nil {
		t.Fatal(err)
	}
	if err := s.ScheduleSysEx(99, sxGMOn); err == nil {
		t.Error("sysex before an earlier message accepted")
	}
	if err := s.ScheduleSysEx(100, sxGMOn); err != nil {
		t.Errorf("sysex at the frame of the last message: %v", err)
	}
	if err := s.Schedule(99, noteOn(0, 60)); err == nil {
		t.Error("message before an earlier sysex accepted")
	}
	readFrames(t, s, 200)
	if err := s.ScheduleSysEx(199, sxGMOn); err == nil {
		t.Error("sysex before the rendered position accepted")
	}
	if err := s.ScheduleSysEx(1<<63-1, sxGMOn); err == nil {
		t.Error("sysex at the maximum frame accepted")
	}
}

func TestScheduleSysExRejectsMalformedData(t *testing.T) {
	cases := map[string][]byte{
		"nil":            nil,
		"no end":         {0xF0, 0x7E, 0x7F, 0x09, 0x01},
		"no start":       {0x7E, 0x7F, 0x09, 0x01, 0xF7},
		"high data byte": {0xF0, 0x7E, 0x80, 0x09, 0x01, 0xF7},
	}
	for name, data := range cases {
		s, _ := newRecSynth(t)
		if err := s.ScheduleSysEx(0, data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestScheduleSysExCopiesData(t *testing.T) {
	s, e := newRecSynth(t)
	data := append([]byte(nil), sxGMOn...)
	if err := s.ScheduleSysEx(0, data); err != nil {
		t.Fatal(err)
	}
	data[4] = 0x02 // Would turn the reset into General MIDI System Off.
	e.calls = nil
	readFrames(t, s, 1)
	if countCalls(e.calls, "sound-off 0") != 1 {
		t.Error("the queued message followed a change of the caller's slice")
	}
}

func TestSynthResetDropsQueuedSysEx(t *testing.T) {
	s, e := newRecSynth(t)
	if err := s.ScheduleSysEx(5, sxGMOn); err != nil {
		t.Fatal(err)
	}
	s.Reset()
	e.calls = nil
	readFrames(t, s, 10)
	if len(e.calls) != 0 {
		t.Errorf("queued sysex survived Reset: %v", e.calls)
	}
}

// countCalls counts the engine calls equal to call.
func countCalls(calls []string, call string) int {
	n := 0
	for _, c := range calls {
		if c == call {
			n++
		}
	}
	return n
}
