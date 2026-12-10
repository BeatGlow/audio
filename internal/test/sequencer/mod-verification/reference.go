package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BeatGlow/audio/media/sequencer"
)

type timingOptions struct {
	endFrame int // Negative for a playable prefix.
	paula    bool
}

// referenceTiming compares each tick boundary against the captured replay.
func referenceTiming(dir string, id, rate int, actual []tick, options timingOptions) (timing, registers string, err error) {
	path := filepath.Join(dir, fmt.Sprintf("%d-%d.csv", id, rate))
	file, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = file.Close() }()
	return compareProTrackerTrace(file, path, rate, actual, options)
}

func compareProTrackerTrace(source io.Reader, path string, rate int, actual []tick, options timingOptions) (string, string, error) {
	if len(actual) == 0 {
		return "no playable ticks", "no playable ticks", nil
	}
	reader := csv.NewReader(source)
	header, err := reader.Read()
	if err != nil {
		return "", "", err
	}
	const baseFields = 36
	const extendedFields = 44
	validFields := len(header) == extendedFields || (options.endFrame < 0 && len(header) == baseFields)
	if !validFields || header[0] != "order" || header[7] != "bpm" {
		return "", "", fmt.Errorf("%s: invalid ProTracker trace header", path)
	}
	elapsed := 0.0
	var capturedEnd int
	var firstStateDifference string
	for i, got := range actual {
		row, err := reader.Read()
		if err == io.EOF {
			return fmt.Sprintf("reference ended after %d comparable ticks", i), firstStateDifference, nil
		}
		if err != nil {
			return "", "", err
		}
		var fields [8]int
		for j := range fields {
			fields[j], err = strconv.Atoi(row[j])
			if err != nil {
				return "", "", fmt.Errorf("%s: reference tick %d: %w", path, i, err)
			}
		}
		at := int64(math.Round(elapsed))
		if options.paula {
			at = int64(fields[4])
			capturedEnd = fields[4] + fields[5]
		}
		want := sequencer.Position{
			Order: fields[0],
			Row:   fields[2],
			Tick:  fields[3],
		}
		if got.Position != want || got.Frame != at || int(got.Speed) != fields[6] || int(got.BPM) != fields[7] {
			return fmt.Sprintf(
				"first timing mismatch at tick %d: reference %+v frame %d speed %d BPM %d, BeatGlow %+v frame %d speed %d BPM %d",
				i,
				want,
				at,
				fields[6],
				fields[7],
				got.Position,
				got.Frame,
				got.Speed,
				got.BPM,
			), firstStateDifference, nil
		}
		if firstStateDifference == "" {
			firstStateDifference, err = compareRegisters(row[8:], got)
			if err != nil {
				return "", "", fmt.Errorf("%s: tick %d: %w", path, i, err)
			}
		}
		if bpm := fields[7]; bpm >= 32 && bpm <= 255 {
			elapsed += float64(rate) * float64(1773447/bpm+1) / 709379
		} else {
			return "", "", fmt.Errorf("%s: unsupported reference BPM %d", path, bpm)
		}
	}
	if firstStateDifference == "" {
		firstStateDifference = matchingRegisters(len(actual))
	}
	if options.endFrame >= 0 {
		row, err := reader.Read()
		if err == nil {
			return fmt.Sprintf("BeatGlow ended after %d ticks before reference order %s row %s tick %s", len(actual), row[0], row[2], row[3]), firstStateDifference, nil
		}
		if err != io.EOF {
			return "", "", err
		}
		final := int(math.Round(elapsed))
		if options.paula {
			final = capturedEnd
		}
		if final != options.endFrame {
			return fmt.Sprintf("end frame mismatch: reference %d, BeatGlow %d", final, options.endFrame), firstStateDifference, nil
		}
	}
	return matchingTiming(len(actual)), firstStateDifference, nil
}

func matchingTiming(count int) string {
	return fmt.Sprintf("%d reference ticks match", count)
}

func matchingRegisters(count int) string {
	return fmt.Sprintf("%d ticks match", count)
}

func compareRegisters(values []string, got tick) (string, error) {
	const fieldsPerChannel = 7
	for channel, actual := range got.Channels {
		base := channel * fieldsPerChannel
		names := [...]string{"sample", "period", "volume", "offset", "length", "loop start", "loop length"}
		observed := [...]int64{int64(actual.Sample), int64(actual.Period), int64(actual.Volume), actual.Offset, actual.Length, actual.LoopStart, actual.LoopLength}
		for field := range names {
			if field >= 3 && actual.Sample == 0 {
				continue
			}
			if field >= 5 && actual.LoopLength <= 2 {
				// A disabled loop has no effective range regardless of its header start.
				continue
			}
			if difference, err := compareRegister(got, channel, names[field], values[base+field], observed[field]); err != nil || difference != "" {
				return difference, err
			}
		}
		base = len(got.Channels)*fieldsPerChannel + 2*channel
		if base < len(values) {
			output := got.OutputChannels[channel]
			if difference, err := compareRegister(got, channel, "Paula period", values[base], int64(output.Period)); err != nil || difference != "" {
				return difference, err
			}
			if difference, err := compareRegister(got, channel, "Paula volume", values[base+1], int64(output.Volume)); err != nil || difference != "" {
				return difference, err
			}
		}
	}
	return "", nil
}

func compareRegister(got tick, channel int, name, reference string, actual int64) (string, error) {
	want, err := strconv.ParseInt(reference, 10, 64)
	if err != nil || want == actual {
		return "", err
	}
	return fmt.Sprintf("first mismatch at %+v frame %d channel %d: %s reference %d, BeatGlow %d",
		got.Position, got.Frame, channel+1, name, want, actual), nil
}
