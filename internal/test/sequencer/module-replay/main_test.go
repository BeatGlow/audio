package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/sequencer/mod"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
	"github.com/BeatGlow/audio/media/sequencer/mod"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func fixtureData(t *testing.T, kind string) []byte {
	t.Helper()
	data, err := fixtures.ReadFile("testdata/ode-to-joy." + kind)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNativeModuleData(t *testing.T) {
	t.Run("mod", func(t *testing.T) {
		m, err := mod.Parse(fixtureData(t, "mod"))
		if err != nil {
			t.Fatal(err)
		}
		if m.Title != "Ode to Joy" || m.Patterns[0][0][3] != (mod.Cell{
			Effect: 15,
			Param:  125,
		}) ||
			m.Patterns[0][0][0] != (mod.Cell{
				Sample: 1,
				Period: 339,
			}) ||
			m.Samples[0].FineTune != 1 || m.Samples[0].LoopStart != 1536 ||
			m.Samples[0].PCM.Frames() != 2048 || m.Samples[0].PCM[0][23] >= 0 {
			t.Fatal("MOD period, CIA command or signed sample metadata changed")
		}
	})
	t.Run("xm", func(t *testing.T) {
		m, err := xm.Parse(fixtureData(t, "xm"))
		if err != nil {
			t.Fatal(err)
		}
		instrument := m.Instruments[0]
		if m.Patterns[0][0][0].Volume != 0x3c || m.Patterns[0][3][0].Note != 97 ||
			instrument.Keymap[52] != 0 || instrument.Keymap[53] != 1 ||
			instrument.Volume.Sustain != 2 || instrument.Volume.Points[2] != (xm.EnvelopePoint{
			Tick:  8,
			Value: 40,
		}) ||
			instrument.Samples[0].PCM.Frames() != 2048 || instrument.Samples[1].PCM.Frames() != 2048 ||
			instrument.Samples[1].Type != 0x11 || instrument.Samples[1].PCM[0][102] <= 0 {
			t.Fatal("XM packed note, envelope, keymap or delta PCM changed")
		}
	})
	t.Run("s3m", func(t *testing.T) {
		m, err := s3m.Parse(fixtureData(t, "s3m"))
		if err != nil {
			t.Fatal(err)
		}
		cell := m.Patterns[0][0][0]
		s := m.Samples[0]
		if !slices.Equal(m.Orders, []uint8{254, 0, 255, 255}) || !slices.Equal(m.PlayableOrders, []int{1}) ||
			!cell.HasEffect || cell.Command != 1 || cell.Param != 6 || !cell.HasVolume || cell.Volume != 47 ||
			m.SampleFormat != 2 || s.Flags != 7 || s.PCM.Channels() != 2 || s.PCM[0][0] != 0 || s.PCM[1][0] != 0 ||
			s.PCM[0][102] == s.PCM[1][102] {
			t.Fatal("S3M order, packed command or unsigned stereo PCM changed")
		}
	})
	t.Run("it", func(t *testing.T) {
		m, err := it.Parse(fixtureData(t, "it"))
		if err != nil {
			t.Fatal(err)
		}
		reused := m.Patterns[0][4][0]
		if !slices.Equal(m.PlayableOrders, []int{1}) || reused.Mask != 0x34 || reused.Note != 52 ||
			reused.Instrument != 1 || reused.Volume != 139 || m.Patterns[0][60][0].Note != 254 ||
			m.Samples[0].C5Speed != 16726 || m.Samples[0].LoopEnd != 2048 {
			t.Fatal("IT native order, packed reuse, note cut or sample metadata changed")
		}
	})
}

func TestMalformedNativeModules(t *testing.T) {
	tests := []struct {
		kind    string
		parse   func([]byte) error
		corrupt func([]byte)
		want    string
	}{
		{
			"mod",
			func(b []byte) error { _, err := mod.Parse(b); return err },
			func(b []byte) { b[25+20] = 65 },
			"sample 1 has invalid volume",
		},
		{
			"xm",
			func(b []byte) error { _, err := xm.Parse(b); return err },
			func(b []byte) { b[345] = 0xff },
			"invalid packing bits",
		},
		{
			"s3m",
			func(b []byte) error { _, err := s3m.Parse(b); return err },
			func(b []byte) { b[226] = 0x60; b[227] = 0xef },
			"invalid note",
		},
		{
			"it",
			func(b []byte) error { _, err := it.Parse(b); return err },
			func(b []byte) { b[296] = 0x80 },
			"invalid channel token",
		},
	}
	for _, tc := range tests {
		t.Run(tc.kind, func(t *testing.T) {
			data := fixtureData(t, tc.kind)
			for _, end := range []int{0, len(data) / 2, len(data) - 1} {
				if err := tc.parse(data[:end]); err == nil {
					t.Errorf("accepted file truncated to %d of %d bytes", end, len(data))
				}
			}
			tc.corrupt(data)
			if err := tc.parse(data); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("malformed %s returned %v, want %q", tc.kind, err, tc.want)
			}
		})
	}
}

func TestMODVibratoDecodesToAudiblePCM(t *testing.T) {
	data := fixtureData(t, "mod")
	data[1086] |= 4
	data[1087] = 0x21
	decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	const frames = 4096 // Cross the row's first three tick boundaries at 48 kHz.
	pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
	// Sources may return short reads, so read until the buffer is full.
	for read := 0; read < frames; {
		part := audio.Buffer[float32]{pcm[0][read:], pcm[1][read:]}
		n, err := decoder.ReadFrames(part)
		if err != nil && (n == 0 || !errors.Is(err, io.EOF)) {
			t.Fatalf("ReadFrames after %d frames = %d, %v", read, n, err)
		}
		if n == 0 {
			t.Fatalf("ReadFrames made no progress after %d frames", read)
		}
		read += n
	}
	if !slices.ContainsFunc(pcm[0][3000:], func(sample float32) bool { return sample != 0 }) {
		t.Fatal("the vibrato note was silent on later ticks")
	}
}

func TestS3MFineVolumeSlideMemory(t *testing.T) {
	m, err := s3m.Parse(fixtureData(t, "s3m"))
	if err != nil {
		t.Fatal(err)
	}
	m.Patterns[0] = s3m.Pattern{}
	m.Patterns[0][0][0] = s3m.Cell{
		HasNote:    true,
		Note:       0x40,
		Instrument: 1,
	}
	m.Patterns[0][1][0] = s3m.Cell{
		HasEffect: true,
		Command:   4,
		Param:     0xfa,
	}
	m.Patterns[0][2][0] = s3m.Cell{
		HasEffect: true,
		Command:   4,
	}

	const rate = 48000
	const tick = 960
	const row = 6 * tick
	m.Speed, m.BPM = 6, 125
	m.Samples[0].Volume = 40
	m.Samples[0].PCM = audio.Buffer[float64]{{0.5, 0.5}, {0.5, 0.5}}
	m.Samples[0].LoopStart, m.Samples[0].LoopEnd = 0, 2
	replay, config, err := s3m.NewReplay[float32](m)
	if err != nil {
		t.Fatal(err)
	}
	player, err := sequencer.NewReplayPlayer(stereoFloat(rate), replay, config)
	if err != nil {
		t.Fatal(err)
	}
	buf := audio.Buffer[float32]{make([]float32, 3*row), make([]float32, 3*row)}
	if n, err := player.ReadFrames(buf); err != nil || n != 3*row {
		t.Fatalf("ReadFrames = %d, %v", n, err)
	}
	initial := buf[0][tick/2]
	if initial <= 0 {
		t.Fatal("sample did not play")
	}
	for _, probe := range []struct {
		frame int
		gain  float32
	}{
		{
			row + tick/2,
			.75,
		},
		{
			2*row - tick/2,
			.75,
		},
		{
			2*row + tick/2,
			.5,
		},
		{
			3*row - tick/2,
			.5,
		},
	} {
		got := buf[0][probe.frame] / initial
		if got < probe.gain-.001 || got > probe.gain+.001 {
			t.Errorf("frame %d gain = %g, want %g", probe.frame, got, probe.gain)
		}
	}
}

func TestS3MHardwareTickBoundaries(t *testing.T) {
	m, err := s3m.Parse(fixtureData(t, "s3m"))
	if err != nil {
		t.Fatal(err)
	}
	m.Patterns[0] = s3m.Pattern{}
	m.MasterVolume |= 128
	m.Speed, m.BPM = 3, 130
	// First three tick boundaries from st3play at 48 kHz, stereo mode.
	for _, tc := range []struct {
		name   string
		clock  s3m.Clock
		frames []int
	}{
		{
			"Sound Blaster Pro",
			s3m.SoundBlasterClock,
			[]int{922, 1845, 2768},
		},
		{
			"Gravis Ultrasound",
			s3m.GravisClock,
			[]int{923, 1846, 2769},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replay, config, err := s3m.NewReplay[float32](m, s3m.WithClock(tc.clock))
			if err != nil {
				t.Fatal(err)
			}
			player, err := sequencer.NewReplayPlayer(stereoFloat(48000), replay, config)
			if err != nil {
				t.Fatal(err)
			}
			frame := 0
			for i, boundary := range tc.frames {
				for _, end := range []int{boundary - 1, boundary} {
					buf := audio.Buffer[float32]{make([]float32, end-frame), make([]float32, end-frame)}
					if n, err := player.ReadFrames(buf); err != nil || n != end-frame {
						t.Fatalf("read to frame %d: %d, %v", end, n, err)
					}
					frame = end
					tick := i
					if end == boundary {
						tick++
					}
					want := sequencer.Position{
						Row:  tick / 3,
						Tick: tick % 3,
					}
					if got := player.Position(); got != want {
						t.Errorf("after %d frames, position = %+v, want %+v", frame, got, want)
					}
				}
			}
		})
	}
}

func stereoFloat(rate int) audio.Format {
	return audio.Format{
		RateHz: rate,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
}

func TestModulePitchFollowsPlayerRateAndLoops(t *testing.T) {
	for _, tc := range modules {
		t.Run(tc.extension, func(t *testing.T) {
			data := fixtureData(t, tc.extension)
			for _, rate := range []int{44100, 48000} {
				player, _, err := tc.open(stereoFloat(rate), data)
				if err != nil {
					t.Fatal(err)
				}
				frames := rate * 350 / 1000
				buf := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
				if n, err := player.ReadFrames(buf); err != nil || n != frames {
					t.Fatalf("%d Hz: read %d frames, %v", rate, n, err)
				}
				if player.Position() != (sequencer.Position{
					Row:  2,
					Tick: 5,
				}) {
					t.Fatalf("%d Hz: playhead %+v at 350ms", rate, player.Position())
				}
				// The one-shot source would end before this window. A
				// loop must still play E4 near 330 Hz at either sink rate.
				signal := make([]float64, rate*40/1000)
				start := rate * 270 / 1000
				for i := range signal {
					signal[i] = float64(buf[0][start+i]+buf[1][start+i]) * .5
				}
				e := demoqa.BandLevel(signal, 330, rate)
				if e < .023 || e < 4*demoqa.BandLevel(signal, 370, rate) {
					t.Fatalf("%d Hz: expected sustained E4, level %.3f", rate, e)
				}
				if err := player.Restart(); err != nil {
					t.Fatal(err)
				}
				again := audio.Buffer[float32]{make([]float32, 513), make([]float32, 513)}
				if n, err := player.ReadFrames(again); err != nil || n != 513 ||
					!slices.Equal(again[0], buf[0][:513]) || !slices.Equal(again[1], buf[1][:513]) {
					t.Fatalf("%d Hz: restart changed opening PCM or failed: %d, %v", rate, n, err)
				}
			}
		})
	}
}

func TestModuleReplayWAVCoverage(t *testing.T) {
	var output, trace bytes.Buffer
	ctx := t.Context()
	if err := demoplay.RenderWAV(ctx, &output, func(format audio.Format) (audio.Source[float32], int, error) {
		return arrange(ctx, format, "", false, "", 220, &trace)
	}); err != nil {
		t.Fatal(err)
	}
	const rate = 48000
	// 64 rows at speed 6 for each native profile. The PAL CIA latch yields
	// 11 extra frames compared with the three 125 BPM software profiles.
	const ciaFrames, softwareFrames, authoredFrames = 368651, 368640, 954240
	left, right, err := demoqa.Stereo16(output.Bytes(), rate, ciaFrames+3*softwareFrames+authoredFrames)
	if err != nil {
		t.Fatal(err)
	}
	mid := make([]float64, len(left))
	var peak float64
	for i := range mid {
		mid[i] = (left[i] + right[i]) * .5
		peak = max(peak, math.Abs(left[i]), math.Abs(right[i]))
	}
	if peak >= .90 {
		t.Fatalf("insufficient headroom: peak %.3f", peak)
	}
	band := func(samples []float64, start, ms, length int, hz float64) float64 {
		from := start + ms*48
		return demoqa.BandLevel(samples[from:from+length*48], hz, rate)
	}
	starts := []int{0, ciaFrames, ciaFrames + softwareFrames, ciaFrames + 2*softwareFrames}
	melody := []int{64, 64, 65, 67, 67, 65, 64, 62, 60, 60, 62, 64, 64, 62, 62}
	for i, fixture := range modules {
		if !strings.Contains(trace.String(), fixture.profile) {
			t.Errorf("trace missing %s", fixture.profile)
		}
		for note, want := range melody {
			start, ms := starts[i], note*480+40
			var key int
			var strength float64
			for _, candidate := range []int{60, 62, 64, 65, 67} {
				hz := 440 * math.Exp2(float64(candidate-69)/12)
				if level := band(mid, start, ms, 40, hz); level > strength {
					key, strength = candidate, level
				}
			}
			if key != want || strength < .045 {
				t.Fatalf("%s note %d: key %d at %.3f, want %d", fixture.extension, note, key, strength, want)
			}
			boundary := start + note*480*48
			if i == 0 {
				boundary = int(math.Round(float64(note*4*6) * 14188 * 48000 / 709379.0))
			}
			if boundary > 0 {
				jump := max(math.Abs(left[boundary]-left[boundary-1]), math.Abs(right[boundary]-right[boundary-1]))
				if jump > .10 {
					t.Errorf("%s note %d has a %.3f jump at its boundary", fixture.extension, note, jump)
				}
			}
		}
		if band(mid, starts[i], 7350, 40, 294) > .002 {
			t.Errorf("%s continued playing after the ending", fixture.extension)
		}
	}
	if l, r := band(left, starts[0], 40, 32, 330), band(right, starts[0], 40, 32, 330); l < 6*r {
		t.Errorf("MOD LRRL lead levels left %.3f, right %.3f", l, r)
	}
	if l, r := band(left, starts[0], 40, 32, 262), band(right, starts[0], 40, 32, 262); r < 3*l {
		t.Errorf("MOD LRRL accompaniment levels left %.3f, right %.3f", l, r)
	}
	xmStart := starts[1]
	if low, high := band(left, xmStart, 40, 32, 330), band(right, xmStart, 990, 32, 349); low < .08 || high < .07 ||
		low < 1.5*band(right, xmStart, 40, 32, 330) || high < 1.5*band(left, xmStart, 990, 32, 349) {
		t.Error("XM keymap did not switch between the left and right samples")
	}
	// FastTracker holds the sustain value on key-off before advancing the release.
	if held, released := band(left, xmStart, 285, 35, 330), band(left, xmStart, 458, 35, 330); held < .035 || released > .012 {
		t.Errorf("XM envelope: held %.3f, released %.3f", held, released)
	}
	s3mStart := starts[2]
	if l, r := band(left, s3mStart, 40, 32, 660), band(right, s3mStart, 40, 32, 660); r < .055 || r < 3*l {
		t.Errorf("S3M native stereo harmonic levels left %.3f, right %.3f", l, r)
	}
	itStart := starts[3]
	if l, r := band(left, itStart, 520, 32, 330), band(right, itStart, 520, 32, 330); l < .08 || l < 2*r {
		t.Errorf("IT packed repeat did not trigger on the left: %.3f, %.3f", l, r)
	}
	if l, r := band(left, itStart, 3900, 32, 262), band(right, itStart, 3900, 32, 262); r < .08 || r < 2*l {
		t.Errorf("IT volume-column pan did not move the melody right: %.3f, %.3f", l, r)
	}
	earlier := starts[3] + softwareFrames
	if band(mid, earlier, 1060, 32, 1320) < .085 || band(mid, earlier, 7864, 25, 392) < .1 {
		t.Error("joined demo is missing the FM lead or pitched PCM answer")
	}
	if kick808, kick909 := band(mid, earlier, 1200, 60, 49), band(mid, earlier, 8000, 60, 49); kick808 < .025 || kick909 > .017 ||
		band(mid, earlier, 7835, 60, 59) < .055 {
		t.Errorf(
			"joined demo is missing a distinct kick attack or tail: 808 %.3f, 909 %.3f",
			kick808,
			kick909,
		)
	}
}

func TestFixtureOnlyEndsAtWAVBoundary(t *testing.T) {
	format := stereoFloat(48000)
	xmFixture := modules[1]
	source, frames, err := xmFixture.open(format, fixtureData(t, "xm"))
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[float32]{make([]float32, frames+1), make([]float32, frames+1)}
	if n, err := source.ReadFrames(block); n != frames || err != io.EOF {
		t.Fatalf("fixture returned %d frames and %v, want %d and EOF", n, err, frames)
	}
	// Mutating the packed length must not allow reads into sample data.
	data := fixtureData(t, "it")
	binary.LittleEndian.PutUint16(data[288:], 3)
	if _, err := it.Parse(data); err == nil {
		t.Fatal("accepted IT pattern with truncated declared payload")
	}
}
