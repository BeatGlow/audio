package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer"
)

type references struct {
	fastTracker, libxmp, openMPT string
	requireFastTracker           bool
}

func (refs references) compare(id, rate int, got audit) error {
	if len(got.Ticks) == 0 {
		return nil
	}
	for _, source := range []struct {
		dir, name string
		native    bool
	}{
		{refs.fastTracker, "FastTracker 2 clone", true},
		{refs.libxmp, "libxmp FT2", false},
	} {
		if source.dir == "" {
			continue
		}
		status, exact, err := referenceTicks(source.dir, id, rate, got, source.native)
		if err != nil {
			return err
		}
		fmt.Printf("    %s: %s\n", source.name, status)
		strict := source.native && refs.requireFastTracker
		pcm, err := comparePCM(source.dir, id, rate, got.Samples, strict)
		if err != nil {
			return err
		}
		if err := verify.PrintPCM(os.Stdout, pcm, rate); err != nil {
			return err
		}
		if strict && (!exact || pcm.Failed != 0 || pcm.Peak > 2.0/32768) {
			return fmt.Errorf("FastTracker 2 parity failed at %d Hz (trace match %t, peak error %g)", rate, exact, pcm.Peak)
		}
	}
	if refs.openMPT != "" {
		var anchors []verify.RowAnchor
		for _, tick := range got.Ticks {
			if tick.Position.Tick == 0 {
				anchors = append(anchors, verify.RowAnchor{Frame: tick.Frame, Order: tick.Position.Order, Row: tick.Position.Row})
			}
		}
		status, err := verify.OpenMPTRows(refs.openMPT, id, rate, anchors)
		if err != nil {
			return err
		}
		fmt.Println("    OpenMPT:", status)
		pcm, err := comparePCM(refs.openMPT, id, rate, got.Samples, false)
		if err != nil {
			return err
		}
		if err := verify.PrintPCM(os.Stdout, pcm, rate); err != nil {
			return err
		}
	}
	return nil
}

func referenceTicks(dir string, id, rate int, actual audit, checkState bool) (string, bool, error) {
	path := filepath.Join(dir, fmt.Sprintf("%d-%d.csv", id, rate))
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = file.Close() }()
	return compareTickTrace(file, path, rate, actual, checkState)
}

func compareTickTrace(input io.Reader, path string, rate int, actual audit, checkState bool) (string, bool, error) {
	reader := csv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return "", false, err
	}
	if len(header) < 8 || header[0] != "order" || header[7] != "bpm" {
		return "", false, fmt.Errorf("%s: invalid XM tick trace", path)
	}

	var elapsed float64
	var firstDrift, firstNormalized, firstState string
	var maxDrift int64
	for index, tick := range actual.Ticks {
		record, err := reader.Read()
		if err == io.EOF {
			return fmt.Sprintf("reference ended after %d ticks", index), false, nil
		}
		if err != nil {
			return "", false, err
		}
		var values [8]int
		for i := range values {
			values[i], err = strconv.Atoi(record[i])
			if err != nil {
				return "", false, fmt.Errorf("%s tick %d: %w", path, index, err)
			}
		}
		want := sequencer.Position{Order: values[0], Row: values[2], Tick: values[3]}
		if tick.Position != want {
			return fmt.Sprintf("first tick-flow difference after %d ticks: reference %+v, BeatGlow %+v", index, want, tick.Position), false, nil
		}
		if values[7] <= 0 {
			return "", false, fmt.Errorf("%s tick %d: invalid reference BPM %d", path, index, values[7])
		}
		if delta := tick.Frame - int64(values[4]); delta != 0 {
			if firstDrift == "" {
				firstDrift = fmt.Sprintf("; first recorded-frame drift %+d at %+v", delta, want)
			}
			maxDrift = max(maxDrift, delta, -delta)
		}
		if at := int64(math.Round(elapsed)); !actual.NativeClock && tick.Frame != at && firstNormalized == "" {
			firstNormalized = fmt.Sprintf("; first normalized frame differs at %+v: reference %d, BeatGlow %d", want, at, tick.Frame)
		}
		if checkState && firstState == "" {
			if len(record) < 8+5*actual.Channels {
				return "", false, fmt.Errorf("%s: reference channel count disagrees with XM", path)
			}
			for ch, state := range actual.State[index*actual.Channels : (index+1)*actual.Channels] {
				for field, observed := range []int{int(state.Instrument), int(state.Sample), state.Period, state.Volume} {
					column := 8 + ch*5 + field
					expected, err := strconv.Atoi(record[column])
					if err != nil {
						return "", false, fmt.Errorf("%s tick %d: %w", path, index, err)
					}
					if observed != expected {
						firstState = fmt.Sprintf("; first state difference at %+v %s: reference %d, BeatGlow %d", want, header[column], expected, observed)
						break
					}
				}
				if firstState != "" {
					break
				}
			}
		}
		elapsed += float64(rate) * 2.5 / float64(values[7])
	}
	extra, err := reader.Read()
	if err != nil && err != io.EOF {
		return "", false, err
	}
	if actual.NativeClock && extra != nil {
		return fmt.Sprintf("reference continues after %d ticks", len(actual.Ticks)), false, nil
	}
	exact := maxDrift == 0 && firstState == ""
	if !actual.NativeClock && firstNormalized == "" {
		firstNormalized = "; normalized frames match"
	}
	if checkState && firstState == "" {
		firstState = "; instrument, sample slot, period and volume match"
	}
	return fmt.Sprintf("%d tick positions match%s; max recorded-frame drift %d%s%s", len(actual.Ticks), firstNormalized, maxDrift, firstDrift, firstState), exact, nil
}

// comparePCM reports the actual common length when the reference runs out.
// CompareSamples checks the format and uses the same fixed bounds as MOD.
func comparePCM(dir string, id, rate int, got []float32, requireLength bool) (verify.PCMComparison, error) {
	path := filepath.Join(dir, fmt.Sprintf("%d-%d.raw", id, rate))
	raw, err := os.ReadFile(path)
	if err != nil {
		return verify.PCMComparison{}, err
	}
	if requireLength && len(raw) != len(got)*2 {
		return verify.PCMComparison{}, fmt.Errorf("%s: reference has %d frames, BeatGlow rendered %d", path, len(raw)/4, len(got)/2)
	}
	if frames := len(raw) / 4; frames < len(got)/2 {
		fmt.Printf("    Reference PCM ends at frame %d; BeatGlow rendered %d frames\n", frames, len(got)/2)
		got = got[:frames*2]
	}
	return verify.CompareSamples(raw, path, rate, 0, got)
}
