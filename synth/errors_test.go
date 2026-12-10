package synth_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
	"github.com/BeatGlow/audio/synth/opl"
)

// Errors carry the package prefix and match the sentinel for their kind:
// invalid input, a mismatched PCM format or an unsupported control.
func TestErrorsMatchSentinels(t *testing.T) {
	malformed := []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01}
	live, clock := newLive(t, 0)
	s := newFloatSynth(t)
	if err := s.Schedule(10, on(0, 60, 100)); err != nil {
		t.Fatal(err)
	}
	_, nilSynth := synth.NewLive[float32](nil, 0)
	_, badTone := synth.NewTone[float32](synthFormat[float32](audio.FloatPCM, 32), 440, 1)
	voice, err := synth.Sine[float32]{}.NewVoice(synthFormat[float32](audio.FloatPCM, 32))
	if err != nil {
		t.Fatal(err)
	}
	_, wrongChannels := s.ReadFrames(audio.NewBuffer[float32](1, 8))
	for _, tc := range []struct {
		name     string
		err      error
		sentinel error
	}{
		{"live sysex", live.SysEx(clock.at(0), malformed), synth.ErrInvalid},
		{"scheduled sysex", s.ScheduleSysEx(10, malformed), synth.ErrInvalid},
		{"live message", live.Message(clock.at(0), midi.Message{Status: midi.NoteOn, Data1: 200}), synth.ErrInvalid},
		{"frame order", s.Schedule(9, on(0, 60, 100)), synth.ErrInvalid},
		{"nil synth", nilSynth, synth.ErrInvalid},
		{"stereo tone", badTone, synth.ErrInvalid},
		{"buffer channels", wrongChannels, audio.ErrFormat},
		{"sine filter", voice.Schedule(synth.VoiceEvent{Control: synth.PCMFilter{}}), errors.ErrUnsupported},
	} {
		if tc.err == nil || !errors.Is(tc.err, tc.sentinel) || !strings.HasPrefix(tc.err.Error(), "synth: ") {
			t.Errorf("%s: got %v, want a synth: error matching %v", tc.name, tc.err, tc.sentinel)
		}
	}
	// Live and scheduled input share one SysEx check.
	if a, b := live.SysEx(clock.at(0), malformed), s.ScheduleSysEx(10, malformed); a == nil || b == nil || a.Error() != b.Error() {
		t.Errorf("SysEx errors differ: %v and %v", a, b)
	}
}

// Errors wrapped on the way out of a score name the track and note but
// carry the package prefix once, and still match their sentinel.
func TestNestedErrorsCarryThePrefixOnce(t *testing.T) {
	format := synthFormat[float32](audio.FloatPCM, 32)
	_, trigger := synth.NewScore(format, time.Second, synth.Track[float32]{
		Instrument: synth.Sine[float32]{},
		Notes:      []synth.Note{{Duration: time.Second, FrequencyHz: 30000, Gain: 1}},
	})
	_, open := synth.NewScore(format, time.Second, synth.Track[float32]{
		Instrument: synth.OPL[float32]{Variant: opl.Variant(255)},
	})
	for _, tc := range []struct {
		name     string
		err      error
		sentinel error
		want     string
	}{
		{"trigger", trigger, synth.ErrInvalid, "synth: track 1: trigger note 1: "},
		{"open voice", open, errors.ErrUnsupported, "synth: open track 1 voice: "},
	} {
		if tc.err == nil || !errors.Is(tc.err, tc.sentinel) || !strings.HasPrefix(tc.err.Error(), tc.want) ||
			strings.Count(tc.err.Error(), "synth: ") != 1 {
			t.Errorf("%s: got %v, want one %q prefix and a match for %v", tc.name, tc.err, tc.want, tc.sentinel)
		}
	}
}
