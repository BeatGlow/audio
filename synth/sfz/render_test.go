package sfz

import (
	"math"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// renderRate is the output and sample rate of the render tests.
const renderRate = 48000

// timedMsg is a MIDI message at a time in seconds.
type timedMsg struct {
	at float64
	m  midi.Message
}

func noteOn(at float64, key, vel uint8) timedMsg {
	return timedMsg{at, midi.Message{Status: midi.NoteOn, Data1: key, Data2: vel}}
}

func noteOff(at float64, key uint8) timedMsg {
	return timedMsg{at, midi.Message{Status: midi.NoteOff, Data1: key}}
}

func ctrl(at float64, cc, val uint8) timedMsg {
	return timedMsg{at, midi.Message{Status: midi.ControlChange, Data1: cc, Data2: val}}
}

// renderSFZ plays the messages through the SFZ text for the seconds, with
// the reverb and chorus sends (CC 91, CC 93) at 0 as in the reference
// renders, and returns the left and right channels. The files are a looping
// 1 kHz sine at s.wav (loop the whole sample with loop_mode=loop_continuous
// loop_start=0 loop_end=47999) and white noise at n.wav, both at
// renderRate.
func renderSFZ(t *testing.T, text string, seconds float64, msgs ...timedMsg) [2][]float32 {
	t.Helper()
	fsys := fstest.MapFS{
		"main.sfz": {Data: []byte(text)},
		"s.wav":    {Data: sineWav(renderRate, 1000)},
		"n.wav":    {Data: noiseWav(renderRate)},
	}
	wt, _ := load(t, fsys, LoadOptions{})
	s, err := synth.NewRenderer[float32](audio.Format{
		RateHz: renderRate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}, wt)
	if err != nil {
		t.Fatal(err)
	}
	msgs = append([]timedMsg{ctrl(0, 91, 0), ctrl(0, 93, 0)}, msgs...)
	for _, m := range msgs {
		if err := s.Schedule(int64(m.at*renderRate), m.m); err != nil {
			t.Fatal(err)
		}
	}
	n := int(seconds * renderRate)
	buf := audio.NewBuffer[float32](2, n)
	if got, err := s.ReadFrames(buf); err != nil || got != n {
		t.Fatalf("ReadFrames = %d, %v", got, err)
	}
	return [2][]float32{buf[0], buf[1]}
}

// powerDB is the power of both channels in dB from t0 to t1 seconds.
func powerDB(b [2][]float32, t0, t1 float64) float64 {
	i0, i1 := int(t0*renderRate), int(t1*renderRate)
	var sum float64
	for _, ch := range b {
		for _, v := range ch[i0:i1] {
			sum += float64(v) * float64(v)
		}
	}
	return 10 * math.Log10(sum/float64(i1-i0)+1e-30)
}

// windowDB is powerDB over 4 ms centred at t.
func windowDB(b [2][]float32, t float64) float64 { return powerDB(b, t-0.002, t+0.002) }

// noiseWav is one second of white noise, mono, from a fixed seed.
func noiseWav(rate int) []byte {
	pcm := make([]int16, rate)
	x := uint32(1)
	for i := range pcm {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		pcm[i] = int16(int32(x>>16)-32768) / 4
	}
	return wavBytes(rate, 1, pcm)
}

// sineLoop is the region opcodes of the looping 1 kHz sine of renderSFZ.
const sineLoop = "sample=s.wav pitch_keycenter=69 loop_mode=loop_continuous loop_start=0 loop_end=47999"

// centsAt is the pitch of the left channel from t0 to t1 seconds in cents
// re 1 kHz, from its upward zero crossings with linear interpolation, or
// NaN with fewer than three.
func centsAt(b [2][]float32, t0, t1 float64) float64 {
	x := b[0][int(t0*renderRate):int(t1*renderRate)]
	var first, last float64
	n := 0
	for i := 0; i+1 < len(x); i++ {
		if x[i] < 0 && x[i+1] >= 0 {
			last = float64(i) + float64(x[i])/float64(x[i]-x[i+1])
			if n == 0 {
				first = last
			}
			n++
		}
	}
	if n < 3 {
		return math.NaN()
	}
	hz := float64(n-1) / (last - first) * renderRate
	return 1200 * math.Log2(hz/1000)
}

// A region plays at the absolute level of sforzando (C: the format sets no
// level, so it matches the sforzando render). In sforzando 1.982 renders a
// looping sine of peak 0.5 at velocity 127 and the default CC7 is at
// -16.20 dBFS in each channel when centred and -13.19 dBFS hard left, and
// CC7 127 adds 4.15 dB. The sine here has peak 16000/32768.
func TestAbsoluteLevelMatchesSforzando(t *testing.T) {
	sample := 20 * math.Log10(16000.0/32768/0.5)
	for _, tc := range []struct {
		name, ops string
		msgs      []timedMsg
		left      float64 // dBFS of the left channel for a sine of peak 0.5.
	}{
		{"centre", "", nil, -16.20},
		{"hard left", "pan=-100", nil, -13.19},
		{"cc7 127", "", []timedMsg{ctrl(0, 7, 127)}, -12.05},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := renderSFZ(t, "<region> "+sineLoop+" "+tc.ops, 0.6, append(tc.msgs, noteOn(0.05, 69, 127))...)
			var sum float64
			x := b[0][int(0.2*renderRate):int(0.5*renderRate)]
			for _, v := range x {
				sum += float64(v) * float64(v)
			}
			got := 10 * math.Log10(sum/float64(len(x)))
			if want := tc.left + sample; math.Abs(got-want) > 0.1 {
				t.Errorf("left channel %.2f dBFS, want %.2f", got, want)
			}
		})
	}
}

// TestSostenutoHoldsSustainedNote checks that a note sustained (key up)
// when sostenuto goes down keeps sounding after sustain lifts, until
// sostenuto lifts. [C] matches the sforzando render: sforzando 1.982 holds
// it at -13.2 dB from 0.65 to 0.95 s and is silent after sostenuto up, and
// sfizz holds it at its held level. The timeline is that render's.
func TestSostenutoHoldsSustainedNote(t *testing.T) {
	b := renderSFZ(t, "<region> sample=s.wav loop_mode=loop_continuous loop_start=0 loop_end=47999 ampeg_release=0.01\n", 1.2,
		ctrl(0.2, 64, 127), noteOn(0.25, 69, 100), noteOff(0.3, 69), ctrl(0.4, 66, 127),
		ctrl(0.6, 64, 0), ctrl(1.0, 66, 0))
	sust, held, after := powerDB(b, 0.32, 0.39), powerDB(b, 0.65, 0.95), powerDB(b, 1.05, 1.15)
	if math.Abs(held-sust) > 0.1 {
		t.Errorf("sustain up, sostenuto down: %.1f dB, want the sustained level %.1f", held, sust)
	}
	if after > -120 {
		t.Errorf("after sostenuto up: %.1f dB, want silence", after)
	}
}
