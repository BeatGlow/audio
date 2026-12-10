package synth_test

import (
	"errors"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

const synthRate = 48000

func synthFormat[T audio.Sample](kind audio.Kind, bits int) audio.Format {
	return audio.Format{RateHz: synthRate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: kind, Bits: bits}}
}

func newFloatSynth(t testing.TB) *synth.Renderer[float32] {
	t.Helper()
	s, err := synth.NewRenderer[float32](synthFormat[float32](audio.FloatPCM, 32), synth.DefaultBank())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func on(ch, key, vel uint8) midi.Message {
	return midi.Message{Status: midi.NoteOn | midi.Status(ch), Data1: key, Data2: vel}
}
func off(ch, key uint8) midi.Message {
	return midi.Message{Status: midi.NoteOff | midi.Status(ch), Data1: key}
}
func program(ch, p uint8) midi.Message {
	return midi.Message{Status: midi.ProgramChange | midi.Status(ch), Data1: p}
}
func schedule(t testing.TB, s *synth.Renderer[float32], frame int64, m midi.Message) {
	t.Helper()
	if err := s.Schedule(frame, m); err != nil {
		t.Fatal(err)
	}
}

func render(t testing.TB, s *synth.Renderer[float32], frames int) audio.Buffer[float32] {
	t.Helper()
	buf := audio.NewBuffer[float32](2, frames)
	n, err := s.ReadFrames(buf)
	if err != nil || n != frames {
		t.Fatalf("ReadFrames = %d, %v", n, err)
	}
	return buf
}

func peakOf(buf audio.Buffer[float32], from, to int) float64 {
	var p float64
	for _, plane := range buf {
		for _, v := range plane[from:to] {
			p = math.Max(p, math.Abs(float64(v)))
		}
	}
	return p
}

// A note must sound, stereo channels must carry the same mono signal, and
// the note must fade to silence after note off while Active tracks it.
func TestSynthNoteOnAndOff(t *testing.T) {
	s := newFloatSynth(t)
	if s.Active() {
		t.Fatal("new synth is active")
	}
	schedule(t, s, 0, on(0, 60, 100))
	schedule(t, s, synthRate/2, off(0, 60))
	buf := render(t, s, synthRate/2)
	if peakOf(buf, 0, synthRate/2) < 0.01 {
		t.Fatal("note is silent")
	}
	for i := range buf[0] {
		if buf[0][i] != buf[1][i] {
			t.Fatalf("channels differ at frame %d", i)
		}
	}
	if !s.Active() {
		t.Fatal("keyed note is not active")
	}
	buf = render(t, s, 30*synthRate)
	if s.Active() {
		t.Fatal("note still active 30 s after note off")
	}
	if p := peakOf(buf, synthRate*29, buf.Frames()); p > 1e-4 {
		t.Fatalf("tail peak %g after release", p)
	}
}

func TestSynthVelocityZeroReleases(t *testing.T) {
	s := newFloatSynth(t)
	schedule(t, s, 0, on(0, 60, 100))
	schedule(t, s, 1000, on(0, 60, 0))
	render(t, s, 2000)
	render(t, s, 30*synthRate)
	if s.Active() {
		t.Fatal("velocity 0 note on did not release the note")
	}
}

func TestSynthVelocityScalesLevel(t *testing.T) {
	peak := func(vel uint8) float64 {
		s := newFloatSynth(t)
		schedule(t, s, 0, on(0, 60, vel))
		buf := render(t, s, 4800)
		return peakOf(buf, 0, 4800)
	}
	loud, soft := peak(127), peak(20)
	if !(loud > 2*soft && soft > 0) {
		t.Fatalf("peaks: velocity 127 %g, velocity 20 %g", loud, soft)
	}
	if loud >= 1 {
		t.Fatalf("full velocity note clips: %g", loud)
	}
}

func TestSynthDrums(t *testing.T) {
	sound := func(key uint8) float64 {
		s := newFloatSynth(t)
		schedule(t, s, 0, on(9, key, 100))
		return peakOf(render(t, s, 4800), 0, 4800)
	}
	if p := sound(36); p < 0.01 {
		t.Fatalf("kick drum peak %g", p)
	}
	if p := sound(20); p != 0 {
		t.Fatalf("unmapped drum key peak %g", p)
	}
	s := newFloatSynth(t)
	schedule(t, s, 0, on(9, 20, 100))
	render(t, s, 10)
	if s.Active() {
		t.Fatal("unmapped drum key is active")
	}
}

func TestSynthProgramChangeSelectsInstrument(t *testing.T) {
	read := func(p uint8) audio.Buffer[float32] {
		s := newFloatSynth(t)
		schedule(t, s, 0, program(0, p))
		schedule(t, s, 0, on(0, 60, 100))
		return render(t, s, 4800)
	}
	a, b := read(0), read(40)
	same := true
	for i := range a[0] {
		if a[0][i] != b[0][i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("programs 0 and 40 render identically")
	}
}

// Program 0 uses two OPL channels per note and program 73 one. For each
// note, the test releases all the others and checks whether the synth stays
// active, which it does only when the note still holds a channel. The
// release of both programs fits in the 5 s the test renders.
func TestSynthPolyphony(t *testing.T) {
	// remaining returns how many of the first n notes still sound after the
	// notes are keyed, judged by releasing notes one by one from the oldest.
	remaining := func(prog uint8, n int) int {
		count := 0
		for i := range n {
			s2 := newFloatSynth(t)
			schedule(t, s2, 0, program(0, prog))
			for j := range n {
				schedule(t, s2, 0, on(0, uint8(60+j), 100))
			}
			// Release every note except note i; if note i was stolen, it
			// already has no keyed channel and the synth falls inactive.
			for j := range n {
				if j != i {
					schedule(t, s2, 1000, off(0, uint8(60+j)))
				}
			}
			render(t, s2, 1000)
			render(t, s2, 5*synthRate) // longer than the release bound of both programs.
			if s2.Active() {
				count++
			}
		}
		return count
	}
	if got := remaining(73, 9); got != 9 {
		t.Fatalf("single-voice program keeps %d of 9 notes", got)
	}
	if got := remaining(73, 10); got != 9 {
		t.Fatalf("single-voice program keeps %d of 10 notes, want 9 (one stolen)", got)
	}
	// 18 voices over 9 channels: notes 6 to 9 keep both, note 5 only its second.
	if got := remaining(0, 9); got != 5 {
		t.Fatalf("two-voice program keeps %d of 9 notes, want 5", got)
	}
}

func TestSynthScheduleValidation(t *testing.T) {
	s := newFloatSynth(t)
	schedule(t, s, 100, on(0, 60, 100))
	if err := s.Schedule(99, on(0, 61, 100)); err == nil {
		t.Fatal("decreasing frame accepted")
	}
	if err := s.Schedule(-1, on(0, 61, 100)); err == nil {
		t.Fatal("negative frame accepted")
	}
	if err := s.Schedule(100, on(0, 61, 100)); err != nil {
		t.Fatalf("equal frame rejected: %v", err)
	}
	for _, m := range []midi.Message{
		{Status: 0x40, Data1: 1},
		{Status: 0xF8},
		{Status: midi.NoteOn, Data1: 0x80, Data2: 1},
		{Status: midi.NoteOn, Data1: 1, Data2: 0x80},
	} {
		if err := s.Schedule(200, m); err == nil {
			t.Fatalf("invalid message %v accepted", m)
		}
	}
	render(t, s, 500)
	if err := s.Schedule(499, on(0, 60, 100)); err == nil {
		t.Fatal("frame before the render position accepted")
	}
	if err := s.Schedule(500, midi.Message{Status: midi.ControlChange, Data1: 7, Data2: 100}); err != nil {
		t.Fatalf("controller rejected: %v", err)
	}
}

func TestSynthValidatesFormatAndBuffer(t *testing.T) {
	bad := synthFormat[float32](audio.FloatPCM, 32)
	bad.RateHz = 0
	if _, err := synth.NewRenderer[float32](bad, synth.DefaultBank()); err == nil {
		t.Fatal("zero rate accepted")
	}
	surround := synthFormat[float32](audio.FloatPCM, 32)
	surround.Layout = audio.Layout{audio.SideLeft, audio.SideRight}
	if _, err := synth.NewRenderer[float32](surround, synth.DefaultBank()); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("layout without front left: %v", err)
	}
	if _, err := synth.NewRenderer[int16](synthFormat[int16](audio.FloatPCM, 32), synth.DefaultBank()); err == nil {
		t.Fatal("sample type mismatch accepted")
	}
	s := newFloatSynth(t)
	if _, err := s.ReadFrames(audio.NewBuffer[float32](1, 10)); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("mono buffer: %v", err)
	}
}

func TestSynthDeterministicAndReset(t *testing.T) {
	play := func(s *synth.Renderer[float32]) audio.Buffer[float32] {
		schedule(t, s, 0, program(0, 4))
		schedule(t, s, 0, on(0, 64, 90))
		schedule(t, s, 700, on(0, 67, 110))
		schedule(t, s, 3000, off(0, 64))
		schedule(t, s, 3000, on(9, 38, 127))
		return render(t, s, 9000)
	}
	equal := func(a, b audio.Buffer[float32]) bool {
		for ch := range a {
			for i := range a[ch] {
				if a[ch][i] != b[ch][i] {
					return false
				}
			}
		}
		return true
	}
	first := play(newFloatSynth(t))
	if peakOf(first, 0, 9000) == 0 {
		t.Fatal("silent")
	}
	if !equal(first, play(newFloatSynth(t))) {
		t.Fatal("two fresh synths differ")
	}
	s := newFloatSynth(t)
	play(s)
	schedule(t, s, 20000, on(0, 70, 100)) // pending message dropped by Reset.
	s.Reset()
	if s.Active() {
		t.Fatal("active after Reset")
	}
	if !equal(first, play(s)) {
		t.Fatal("render after Reset differs from a fresh synth")
	}
}

// Messages split a read into blocks; the result must not depend on how the
// caller sizes its reads.
func TestSynthReadSizeIndependent(t *testing.T) {
	setup := func() *synth.Renderer[float32] {
		s := newFloatSynth(t)
		schedule(t, s, 0, on(0, 60, 100))
		schedule(t, s, 1234, on(0, 64, 100))
		schedule(t, s, 2999, off(0, 60))
		return s
	}
	whole := render(t, setup(), 6000)
	s := setup()
	var parts []float32
	for _, n := range []int{1, 1233, 7, 1500, 3259} {
		parts = append(parts, render(t, s, n)[0]...)
	}
	for i, v := range whole[0] {
		if parts[i] != v {
			t.Fatalf("frame %d differs between read sizes", i)
		}
	}
}

func TestSynthIntegerEncodings(t *testing.T) {
	s, err := synth.NewRenderer[int16](synthFormat[int16](audio.SignedPCM, 16), synth.DefaultBank())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Schedule(0, on(0, 60, 127)); err != nil {
		t.Fatal(err)
	}
	buf := audio.NewBuffer[int16](2, 4800)
	if _, err := s.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	var peak int16
	for _, v := range buf[0] {
		peak = max(peak, v, -v)
	}
	if peak < 500 || peak == math.MaxInt16 {
		t.Fatalf("int16 peak %d", peak)
	}
	u, err := synth.NewRenderer[uint8](synthFormat[uint8](audio.UnsignedPCM, 8), synth.DefaultBank())
	if err != nil {
		t.Fatal(err)
	}
	ub := audio.NewBuffer[uint8](2, 100)
	if _, err := u.ReadFrames(ub); err != nil {
		t.Fatal(err)
	}
	for _, v := range ub[0] {
		if v != 128 {
			t.Fatalf("silent uint8 sample %d, want 128", v)
		}
	}
}

func BenchmarkSynthOPL(b *testing.B) {
	const seconds = 3
	chord := []uint8{48, 52, 55, 60, 64, 67}
	run := func(b *testing.B, bench func(b *testing.B) (schedule func(int64, midi.Message) error, read func() error)) {
		b.ReportAllocs()
		sched, read := bench(b)
		for _, k := range chord {
			if err := sched(0, on(0, k, 100)); err != nil {
				b.Fatal(err)
			}
		}
		b.ResetTimer()
		for range b.N {
			if err := read(); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(seconds*synthRate), "ns/frame")
	}
	b.Run("int16", func(b *testing.B) {
		run(b, func(b *testing.B) (func(int64, midi.Message) error, func() error) {
			s, err := synth.NewRenderer[int16](synthFormat[int16](audio.SignedPCM, 16), synth.DefaultBank())
			if err != nil {
				b.Fatal(err)
			}
			buf := audio.NewBuffer[int16](2, seconds*synthRate)
			return s.Schedule, func() error { _, err := s.ReadFrames(buf); return err }
		})
	})
	b.Run("float32", func(b *testing.B) {
		run(b, func(b *testing.B) (func(int64, midi.Message) error, func() error) {
			s := newFloatSynth(b)
			buf := audio.NewBuffer[float32](2, seconds*synthRate)
			return s.Schedule, func() error { _, err := s.ReadFrames(buf); return err }
		})
	})
}

// pitchHz estimates the fundamental of x by autocorrelation. It takes the
// shortest lag whose correlation is within 10 percent of the best one, which
// avoids picking a multiple of the period, and refines it with a parabola.
func pitchHz(x []float32, rate int, minHz, maxHz float64) float64 {
	lo, hi := int(float64(rate)/maxHz), int(float64(rate)/minHz)
	corr := make([]float64, hi+2)
	best := 0.0
	for lag := lo - 1; lag <= hi+1; lag++ {
		var sum float64
		for i := 0; i+lag < len(x); i++ {
			sum += float64(x[i]) * float64(x[i+lag])
		}
		corr[lag] = sum
		if lag >= lo && lag <= hi {
			best = math.Max(best, sum)
		}
	}
	for lag := lo; lag <= hi; lag++ {
		if corr[lag] >= 0.9*best && corr[lag] >= corr[lag-1] && corr[lag] >= corr[lag+1] {
			a, b, c := corr[lag-1], corr[lag], corr[lag+1]
			shift := 0.0
			if d := a - 2*b + c; d != 0 {
				shift = 0.5 * (a - c) / d
			}
			return float64(rate) / (float64(lag) + shift)
		}
	}
	return 0
}

func within(got, want, fraction float64) bool { return math.Abs(got-want) <= want*fraction }

// General MIDI program 0 at key 69 (A4) must sound at 440 Hz, even though
// the GENMIDI bank stores its notes one octave above MIDI and offsets this
// program by -12.
func TestSynthPitchAtConcertA(t *testing.T) {
	s := newFloatSynth(t)
	schedule(t, s, 0, on(0, 69, 127))
	buf := render(t, s, synthRate)
	got := pitchHz(buf[0][synthRate/4:synthRate/2], synthRate, 100, 1000)
	if !within(got, 440, 0.01) {
		t.Fatalf("program 0 key 69 sounds at %.2f Hz, want 440 Hz", got)
	}
}

// A fixed percussion instrument plays its own note and ignores the voice
// offset. The three toms share one patch whose carrier runs at half the note
// frequency; they are fixed at DMX notes 37, 40 and 43, which are the MIDI
// notes 49, 52 and 55 an octave up.
func TestSynthFixedDrumIgnoresOffset(t *testing.T) {
	for _, tc := range []struct {
		key  uint8
		note float64
	}{{45, 49}, {47, 52}, {48, 55}} {
		s := newFloatSynth(t)
		schedule(t, s, 0, on(9, tc.key, 127))
		buf := render(t, s, synthRate/2)
		want := 440 * math.Exp2((tc.note-69)/12) / 2
		got := pitchHz(buf[0][synthRate/50:synthRate/5], synthRate, 40, 400)
		if !within(got, want, 0.03) {
			t.Errorf("drum key %d sounds at %.2f Hz, want %.2f Hz", tc.key, got, want)
		}
	}
}

// Released voices stop counting as active once the output has been inaudible
// for a while, not after the time bound of their release rate.
func TestSynthActiveEndsNearAudibleEnd(t *testing.T) {
	const step = 1024
	for _, prog := range []uint8{0, 40, 73} {
		s := newFloatSynth(t)
		schedule(t, s, 0, program(0, prog))
		schedule(t, s, 0, on(0, 60, 100))
		schedule(t, s, synthRate/2, off(0, 60))
		render(t, s, synthRate/2)
		var pos, lastAudible int
		for s.Active() && pos < 30*synthRate {
			buf := render(t, s, step)
			for i, v := range buf[0] {
				if math.Abs(float64(v)) > 1.0/32768 {
					lastAudible = pos + i
				}
			}
			pos += step
		}
		if s.Active() {
			t.Fatalf("program %d still active 30 s after note off", prog)
		}
		if gap := pos - lastAudible; gap > synthRate/2 {
			t.Errorf("program %d: active %.2f s after the last audible sample", prog, float64(gap)/synthRate)
		}
	}
}
