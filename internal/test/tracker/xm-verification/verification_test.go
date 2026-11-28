package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/internal/test/tracker/internal/verify"
	"github.com/BeatGlow/audio/tracker/xm"
)

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	raw, err := fixtures.ReadFile("reference/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestXMCalibrationPCMAgainstFastTracker(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			got, err := render(song, rate, 113, rate/4, true)
			if err != nil {
				t.Fatal(err)
			}
			name := fmt.Sprintf("calibration-%d.s16le", rate)
			pcm, err := verify.CompareSamples(fixture(t, name), name, rate, 0, got.Samples)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("RMS %.6f peak %.6f, correlation %.6f", pcm.RMS, pcm.Peak, pcm.Correlation)
			if pcm.Frames != rate/4 || pcm.RMS > .002 || pcm.Peak > .006 || pcm.Correlation < .9999 {
				t.Fatalf("calibration PCM differs: %+v", pcm)
			}
			native, err := renderWithOptions(song, rate, 113, rate/4, true, xm.ReplayOptions{FastTrackerWAV: true})
			if err != nil {
				t.Fatal(err)
			}
			match, err := verify.CompareSamples(fixture(t, name), name, rate, 0, native.Samples)
			if err != nil {
				t.Fatal(err)
			}
			if match.Frames != rate/4 || match.Peak > 1.0/32768 {
				t.Fatalf("native WAV mode differs by more than one signed 16-bit PCM count: %+v", match)
			}
		})
	}
}

func TestXMBaselineControlsAgainstFastTracker(t *testing.T) {
	song, err := xm.Parse(fixture(t, "baseline-check.xm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			small, err := render(song, rate, 113, 2*rate, false)
			if err != nil {
				t.Fatal(err)
			}
			large, err := render(song, rate, 1024, 2*rate, false)
			if err != nil {
				t.Fatal(err)
			}
			if small.PCM != large.PCM || small.Frames != 2*rate || small.Stop != large.Stop ||
				small.Terminal != "duration bound" || !slices.Equal(small.Ticks, large.Ticks) ||
				!slices.Equal(small.State, large.State) {
				t.Fatalf("replay was incomplete or changed with read size: %d frames, %s", small.Frames, small.Terminal)
			}
			name := fmt.Sprintf("baseline-check-%d.csv", rate)
			status, _, err := compareTickTrace(bytes.NewReader(fixture(t, name)), name, rate, small, true)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(status, "normalized frames match") || !strings.HasSuffix(status, "instrument, sample slot, period and volume match") {
				t.Fatal(status)
			}
			if small.Stop.Order != 2 || small.Stop.Row < 2 {
				t.Fatalf("combined jump and break did not reach the intended destination: %+v", small.Stop)
			}
		})
	}
}

func TestXMNativeDeltaSamplesAndBounds(t *testing.T) {
	raw := fixture(t, "calibration.xm")
	song, err := xm.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	inst := song.Instruments[0]
	left, right := inst.Samples[0], inst.Samples[1]
	if song.Version != 0x0104 || song.Channels != 4 || inst.Keymap[48] != 0 || inst.Keymap[60] != 1 ||
		left.Length != 2048 || right.Length != 4096 || right.LoopStart != 2048 ||
		left.PCM[0][8] != 72.0/128 || left.PCM[0][24] != -72.0/128 ||
		right.PCM[0][8] != 18350.0/32768 || right.PCM[0][24] != -18350.0/32768 {
		t.Fatalf("native XM keymap, widths, word units or decoded samples changed")
	}
	for _, n := range []int{79, 335, 500, len(raw) - 1} {
		if _, err := xm.Parse(raw[:n]); err == nil {
			t.Fatalf("parsed truncated file at byte %d", n)
		}
	}
}

func TestXMReleaseTailAndEOF(t *testing.T) {
	song, err := xm.Parse(fixture(t, "baseline-check.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Orders = []uint8{0}
	song.Patterns[0] = song.Patterns[0][:8]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][2][0] = xm.Cell{Note: 97}
	out, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Frames != 38400 || out.Terminal != "EOF" {
		t.Fatalf("unexpected XM ending at %d, %s", out.Frames, out.Terminal)
	}
	peak := func(from, to int) float32 {
		var peak float32
		for _, sample := range out.Samples[2*from : 2*to] {
			peak = max(peak, sample, -sample)
		}
		return peak
	}
	sustain := peak(5500, 8500)
	tail := peak(11000, 12200)
	if sustain <= .08 || tail <= .01 || tail >= sustain || peak(18000, out.Frames) != 0 {
		t.Fatalf("expected sustain, audible release and silence: sustain %.4f, release %.4f", sustain, tail)
	}
}

func TestXMAmigaPeriodsAndNoteOffWithoutEnvelope(t *testing.T) {
	raw := fixture(t, "calibration.xm")
	raw[74] = 0
	song, err := xm.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0][1][0] = xm.Cell{Note: 97}
	song.Patterns[0][1][1] = xm.Cell{Note: 97}
	got, err := render(song, 48000, 113, 9600, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.State) < (song.Speed+1)*song.Channels {
		t.Fatal("replay stopped before note-off")
	}
	// Recorded from the clone with the calibration fixture's Amiga flag.
	if got.State[0].Period != 1706 || got.State[1].Period != 862 {
		t.Fatalf("wrong Amiga periods: %d and %d", got.State[0].Period, got.State[1].Period)
	}
	off := song.Speed * song.Channels
	if got.State[off].Volume != 0 || got.State[off+1].Volume != 0 {
		t.Fatal("note-off left a nonzero native volume")
	}
	for _, sample := range got.Samples[2*4800:] {
		if sample != 0 {
			t.Fatal("note-off left an audible sample without a volume envelope")
		}
	}
}
