package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func TestFocusedMODMatchesProTrackerRegistersAndClock(t *testing.T) {
	m, err := mod.Parse(fixture(t, "baseline-check.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			a, err := render(m, rate, 2*rate, 113, false)
			if err != nil {
				t.Fatal(err)
			}
			b, err := render(m, rate, 2*rate, 1024, false)
			if err != nil {
				t.Fatal(err)
			}
			if !equal(a, b) || a.Frames != 2*rate || a.Final != "duration bound" {
				t.Fatalf("read sizes diverged or fixture stopped: %d frames, %s", a.Frames, a.Final)
			}
			trace := fixture(t, fmt.Sprintf("baseline-check-%d.csv", rate))
			timing, state, err := compareProTrackerTrace(bytes.NewReader(trace), "focused", rate, a.Ticks, timingOptions{endFrame: -1})
			if err != nil {
				t.Fatal(err)
			}
			if timing != fmt.Sprintf("%d reference ticks match", len(a.Ticks)) || state != fmt.Sprintf("%d ticks match", len(a.Ticks)) {
				t.Fatalf("independent reference comparison: %s, %s", timing, state)
			}
			anchors := map[sequencer.Position]tick{}
			for _, event := range a.Ticks {
				if event.Position.Tick == 0 {
					anchors[event.Position] = event
				}
				if event.Position.Order == 1 {
					t.Fatal("order jump visited its skipped order")
				}
			}
			if at, ok := anchors[sequencer.Position{
				Order: 2,
				Row:   2,
			}]; !ok || at.Speed != 4 || at.BPM != 150 {
				t.Fatalf("missing normal pattern break with changed timing: %+v", at)
			}
		})
	}
}

func TestMODEffectsMatchProTrackerThroughSongEnd(t *testing.T) {
	m, err := mod.Parse(fixture(t, "effects-check.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			shortReads, err := render(m, rate, 3*rate, 113, false)
			if err != nil {
				t.Fatal(err)
			}
			longReads, err := render(m, rate, 3*rate, 1024, false)
			if err != nil {
				t.Fatal(err)
			}
			if shortReads.Final != "EOF" || !equal(shortReads, longReads) {
				t.Fatalf("reads diverged or song did not reach EOF: %s and %s", shortReads.Final, longReads.Final)
			}
			name := fmt.Sprintf("effects-check-%d.csv.gz", rate)
			source, err := gzip.NewReader(bytes.NewReader(fixture(t, name)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = source.Close() })
			timing, state, err := compareProTrackerTrace(source, name, rate, shortReads.Ticks, timingOptions{endFrame: shortReads.Frames})
			if err != nil {
				t.Fatal(err)
			}
			count := len(shortReads.Ticks)
			if timing != matchingTiming(count) || state != matchingRegisters(count) {
				t.Fatalf("independent reference comparison: %s; %s", timing, state)
			}
		})
	}
}

func TestMODPaulaPCMMatchesDMAFilterAndLoopInversionReference(t *testing.T) {
	m, err := mod.Parse(fixture(t, "mixer-check.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			name := fmt.Sprintf("mixer-check-%d.s16le.gz", rate)
			capture, err := gzip.NewReader(bytes.NewReader(fixture(t, name)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = capture.Close() })
			pcm, err := io.ReadAll(capture)
			if err != nil {
				t.Fatal(err)
			}

			options := renderOptions{capture: true, stopAtOrderLoop: true, paula: true}
			got, err := renderWithOptions(m, rate, 3*rate, 113, options)
			if err != nil {
				t.Fatal(err)
			}
			options.capture = false
			largerReads, err := renderWithOptions(m, rate, 3*rate, 1024, options)
			if err != nil {
				t.Fatal(err)
			}
			const tailFrames = 32
			if got.Final != io.EOF.Error() || got.Frames != len(pcm)/4-tailFrames || !equal(got, largerReads) {
				t.Fatalf("read sizes diverged or the Paula render missed reference EOF: %d frames, %s", got.Frames, got.Final)
			}
			comparison, err := verify.CompareSamples(pcm, name, rate, 0, got.Samples)
			if err != nil {
				t.Fatal(err)
			}
			if comparison.Failed != 0 {
				t.Fatalf("Paula DMA, filter or loop inversion outside reference PCM bounds: %+v", comparison)
			}
		})
	}
}

func TestCalibrationMODMatchesOpenMPTLinearPCM(t *testing.T) {
	m, err := mod.Parse(fixture(t, "calibration.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			frames := rate / 4
			got, err := render(m, rate, frames, 113, true)
			if err != nil {
				t.Fatal(err)
			}
			reference := fixture(t, fmt.Sprintf("calibration-%d.s16le", rate))
			out, err := verify.CompareSamples(reference, "OpenMPT calibration", rate, 0, got.Samples)
			if err != nil {
				t.Fatal(err)
			}
			if out.Frames != frames || out.RMS > .00015 || out.Peak > .001 || out.Correlation < .99999 {
				t.Fatalf("linear reference mismatch: %+v", out)
			}
			for frame := range frames {
				if math.Abs(float64(got.Samples[2*frame]-got.Samples[2*frame+1])) > 1e-7 {
					t.Fatalf("paired hard-panned channels disagree at frame %d", frame)
				}
			}
		})
	}
}

func TestMODNativeWordsAndValidation(t *testing.T) {
	raw := fixture(t, "baseline-check.mod")
	m, err := mod.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "PAL baseline gates" || m.Restart != 127 || m.SongLength != 3 || m.Orders[:3][2] != 2 ||
		m.Patterns[0][0][2] != (mod.Cell{
			Period: 428,
			Sample: 31,
		}) ||
		m.Patterns[0][8][0] != (mod.Cell{
			Period: 428,
			Sample: 1,
			Effect: 9,
			Param:  2,
		}) {
		t.Fatal("native order, period, instrument nibbles or command were changed")
	}
	if m.Samples[0].Length != 2*int64(binary.BigEndian.Uint16(raw[42:44])) ||
		m.Samples[0].LoopStart != 512 || m.Samples[0].LoopLength != 1536 || m.Samples[0].FineTune != 2 ||
		m.Samples[30].FineTune != -1 || m.Samples[30].PCM[0][3] != -1 {
		t.Fatal("sample word sizes, signed PCM, loop bounds or finetune changed")
	}
	for _, end := range []int{0, 1083, 1084 + 1024*3 - 1, len(raw) - 1} {
		if _, err := mod.Parse(raw[:end]); err == nil {
			t.Errorf("accepted truncated MOD of %d bytes", end)
		}
	}
	for _, tc := range []struct {
		name  string
		at    int
		value byte
	}{
		{
			"signature",
			1080,
			'?',
		},
		{
			"order",
			952,
			128,
		},
		{
			"volume",
			45,
			65,
		},
		{
			"loop start",
			47,
			0xff,
		},
		{
			"sample nibble",
			1084,
			0xf1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bytes.Clone(raw)
			b[tc.at] = tc.value
			if _, err := mod.Parse(b); err == nil {
				t.Fatal("accepted invalid native field")
			}
		})
	}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := documents.ReadFile("reference/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMODOneShotClearsDMAFallbackWordAndEnds(t *testing.T) {
	raw := bytes.Clone(fixture(t, "baseline-check.mod"))
	const sampleOffset = 1084 + 3*1024 + 2048
	raw[sampleOffset] = 112
	raw[sampleOffset+1] = 128
	m, err := mod.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	m.SongLength = 1
	m.Patterns[0] = mod.Pattern{}
	m.Patterns[0][0][0] = mod.Cell{
		Sample: 31,
		Period: 428,
	}
	m.Patterns[0][0][1] = mod.Cell{
		Effect: 15,
		Param:  1,
	}
	m.Patterns[0][1][0] = mod.Cell{
		Effect: 11,
		Param:  1,
	}
	got, err := render(m, 48000, 48000, 113, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Final != "EOF" || got.Frames != 1920 {
		t.Fatalf("one-shot read %d frames, %s", got.Frames, got.Final)
	}
	if got.Samples[0] != 0 || got.Samples[2] != 0 || got.Samples[4] != 0 || got.Samples[6] != 0 {
		t.Fatalf("one-shot DMA word was audible: %v", got.Samples[:8])
	}
	if got.Samples[12] == 0 {
		t.Fatal("the rest of the one-shot never sounded")
	}
	for _, sample := range got.Samples[2*1600:] {
		if sample != 0 {
			t.Fatal("one-shot continued into its silent tail")
		}
	}
	if m.Samples[30].PCM[0][0] != 112.0/128 || m.Samples[30].PCM[0][1] != -1 {
		t.Fatal("building the replay changed the preserved sample data")
	}
}
