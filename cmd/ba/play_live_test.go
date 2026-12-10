package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

func TestPumpMIDIPlaysTheBytesItReads(t *testing.T) {
	voice, err := synth.NewRenderer[int16](audio.Format{
		RateHz:   liveRateHz,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}, synth.DefaultBank())
	if err != nil {
		t.Fatal(err)
	}
	live, err := synth.NewLive(voice, liveLatency)
	if err != nil {
		t.Fatal(err)
	}
	// Program change, then a note on with running status for a second key.
	input := bytes.NewReader([]byte{0xC0, 19, 0x90, 60, 100, 64, 100})
	var warn bytes.Buffer
	if err := pumpMIDI(input, live, &warn); err != io.EOF {
		t.Fatalf("pumpMIDI = %v, want io.EOF at the end of the input", err)
	}
	if warn.Len() != 0 {
		t.Fatalf("pump warned: %q", warn.String())
	}
	buf := audio.NewBuffer[int16](2, liveRateHz/2)
	if _, err := live.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	var peak int16
	for _, v := range buf[0] {
		peak = max(peak, v, -v)
	}
	if peak < 100 {
		t.Fatalf("live notes are silent: peak %d", peak)
	}
}

func TestPlayMIDIInputRejectsBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"latency without input", []string{"play", "--midi-latency", "5ms", "song.mid"}, "--midi-latency applies to --midi-in only"},
		{"filename with input", []string{"play", "--midi-in", "hw:0,0,0", "song.mid"}, "takes no filename"},
		{"negative latency", []string{"play", "--midi-in", "hw:0,0,0", "--midi-latency", "-1ms"}, "must not be negative"},
		{"bad port name", []string{"play", "--midi-in", "default"}, "needs the hw: prefix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := newCommand(io.Discard, io.Discard).Run(t.Context(), append([]string{"ba"}, tc.args...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestHelpDocumentsLiveMIDIOnPlay(t *testing.T) {
	var out bytes.Buffer
	if err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", "play", "--help"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--midi-in", "--midi-latency", "ba play --midi-in"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("ba play --help does not mention %q:\n%s", want, out.String())
		}
	}
}

// drainingReader serves head, calls drain as the output goroutine would, then
// serves tail.
type drainingReader struct {
	head, tail []byte
	drain      func()
	drained    bool
}

func (d *drainingReader) Read(p []byte) (int, error) {
	if len(d.head) == 0 && !d.drained {
		d.drained = true
		d.drain()
	}
	src := &d.head
	if d.drained {
		src = &d.tail
	}
	if len(*src) == 0 {
		return 0, io.EOF
	}
	n := copy(p, *src)
	*src = (*src)[n:]
	return n, nil
}

// Dropped messages may include note offs, so the pump releases every note
// once the queue takes messages again.
func TestPumpMIDIReleasesNotesAfterOverflow(t *testing.T) {
	voice, err := synth.NewRenderer[int16](audio.Format{
		RateHz:   liveRateHz,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}, synth.DefaultBank())
	if err != nil {
		t.Fatal(err)
	}
	live, err := synth.NewLive(voice, 0)
	if err != nil {
		t.Fatal(err)
	}
	var burst []byte
	for range 6000 { // More than the queue holds, and no note off.
		burst = append(burst, 0x90, 60, 100)
	}
	buf := audio.NewBuffer[int16](2, liveRateHz/10)
	input := &drainingReader{
		head: burst,
		tail: []byte{0xE0, 0, 64},
		drain: func() {
			if _, err := live.ReadFrames(buf); err != nil {
				t.Error(err)
			}
		},
	}
	var warn bytes.Buffer
	if err := pumpMIDI(input, live, &warn); err != io.EOF {
		t.Fatalf("pumpMIDI = %v", err)
	}
	if !strings.Contains(warn.String(), "Dropping MIDI messages") {
		t.Fatalf("no overflow warning: %q", warn.String())
	}
	long := audio.NewBuffer[int16](2, 30*liveRateHz)
	if _, err := live.ReadFrames(long); err != nil {
		t.Fatal(err)
	}
	var peak int16
	for _, v := range long[0][29*liveRateHz:] {
		peak = max(peak, v, -v)
	}
	if peak > 2 {
		t.Fatalf("a note still sounds after the overflow: peak %d", peak)
	}
}
