package main

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMDelayedRowsAndPatternLoopsPreserveTickOrder(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:5]
	song.Speed = 2
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x0e, Param: 0x60}
	song.Patterns[0][2][0] = xm.Cell{Effect: 0x0e, Param: 0xe2}
	song.Patterns[0][3][0] = xm.Cell{Effect: 0x0e, Param: 0x62}
	got, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM stopped before the pattern loop ended: %s", got.Terminal)
	}
	rows := []int{0, 1, 2, 2, 2, 3, 1, 2, 2, 2, 3, 1, 2, 2, 2, 3, 4}
	if len(got.Ticks) != len(rows)*2 {
		t.Fatalf("got %d ticks, want %d", len(got.Ticks), len(rows)*2)
	}
	for i, row := range rows {
		for ti := range 2 {
			event := got.Ticks[2*i+ti]
			if want := (sequencer.Position{Row: row, Tick: ti}); event.Position != want || event.Frame != int64(2*i+ti)*960 {
				t.Errorf("tick %d = %+v, expected position %+v at frame %d", 2*i+ti, event, want, (2*i+ti)*960)
			}
		}
	}
}

func TestXMMultiRetriggerRemembersItsIntervalAndVolumeChange(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:3]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x1b, Param: 0x92}
	song.Patterns[0][2][0] = xm.Cell{Effect: 0x1b}
	out, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Terminal != "EOF" {
		t.Fatalf("multi-retrigger did not finish: %s", out.Terminal)
	}
	for offset, volume := range []int{54, 55, 55, 56, 56, 57, 57, 58, 58, 59} {
		tick := song.Speed + offset
		if got := out.State[tick*song.Channels].Volume; got != volume {
			t.Errorf("tick %d volume = %d, want %d", tick, got, volume)
		}
	}
	for _, at := range []int{6, 8, 10, 12, 14} {
		i := at * 1920
		if out.Samples[i] != 0 || out.Samples[i+2] == 0 {
			t.Errorf("tick %d did not restart the sample cursor", at)
		}
	}
}

func TestXMWAVModeUsesFastTrackerIntegerTickLengths(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		for _, bpm := range []int{130, 140} {
			song.BPM = bpm
			out, err := renderWithOptions(song, rate, 113, rate/2, false, replayOptions{wav: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Ticks) < 2 {
				t.Fatal("replay produced too few ticks to check its clock")
			}
			whole := rate * 5 / (2 * bpm)
			for tick, event := range out.Ticks {
				want := tick * whole
				if bpm == 130 && tick != 0 {
					want-- // A fractional frame carries after the first reference tick.
				}
				if event.Frame != int64(want) {
					t.Fatalf("%d Hz at %d BPM, tick %d was at %d, want %d", rate, bpm, tick, event.Frame, want)
				}
			}
		}
	}
}

func TestXMNativeRepeatUsesTheRestartOrderWithoutResettingTheSample(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Speed, song.Restart = 2, 1
	song.Orders = []uint8{0, 1}
	song.Patterns = []xm.Pattern{song.Patterns[0][:1], {make([]xm.Cell, song.Channels)}}
	out, err := renderWithOptions(song, 48000, 113, 48000, true, replayOptions{additionalPlays: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Terminal != "EOF" || len(out.Ticks) != 6 {
		t.Fatalf("native repeat ended as %s with %d ticks", out.Terminal, len(out.Ticks))
	}
	for i, order := range []int{0, 0, 1, 1, 1, 1} {
		if out.Ticks[i].Position.Order != order {
			t.Fatalf("tick %d has order %d, want %d", i, out.Ticks[i].Position.Order, order)
		}
	}
	continuous := *song
	continuous.Orders = []uint8{0}
	continuous.Patterns = []xm.Pattern{{song.Patterns[0][0], song.Patterns[1][0], song.Patterns[1][0]}}
	reference, err := render(&continuous, 48000, 1024, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if reference.PCM != out.PCM {
		t.Fatal("native order repeat changed the held samples")
	}
}

func TestXMF00StopsAfterTheCommandTick(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x0f}
	out, err := render(song, 48000, 113, 48000, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Terminal != "EOF" || out.Frames != (song.Speed+1)*960 {
		t.Fatalf("F00 stopped after %d frames, %s", out.Frames, out.Terminal)
	}
}
