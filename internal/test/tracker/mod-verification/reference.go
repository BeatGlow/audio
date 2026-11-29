package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BeatGlow/audio/tracker"
)

// referenceTiming compares the playable prefix. The ProTracker clone floors
// its output boundaries. BeatGlow rounds cumulative PAL CIA intervals.
func referenceTiming(dir string, id, rate int, actual []tick) (timing, registers string, err error) {
	path := filepath.Join(dir, fmt.Sprintf("%d-%d.csv", id, rate))
	file, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = file.Close() }()
	return compareProTrackerTrace(file, path, rate, actual)
}

func compareProTrackerTrace(source io.Reader, path string, rate int, actual []tick) (string, string, error) {
	if len(actual) == 0 {
		return "no playable ticks", "no playable ticks", nil
	}
	reader := csv.NewReader(source)
	header, err := reader.Read()
	if err != nil {
		return "", "", err
	}
	if len(header) != 36 || header[0] != "order" || header[7] != "bpm" {
		return "", "", fmt.Errorf("%s: invalid ProTracker trace header", path)
	}
	elapsed := 0.0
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
		want := tracker.Position{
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
		firstStateDifference = fmt.Sprintf("%d ticks match", len(actual))
	}
	return fmt.Sprintf("%d reference ticks match", len(actual)), firstStateDifference, nil
}

func compareRegisters(values []string, got tick) (string, error) {
	for channel, actual := range got.Channels {
		base := channel * 7
		names := [...]string{"sample", "period", "volume", "offset", "length", "loop start", "loop length"}
		observed := [...]int64{int64(actual.Sample), int64(actual.Period), int64(actual.Volume), actual.Offset, actual.Length, actual.LoopStart, actual.LoopLength}
		for field := range names {
			want, err := strconv.ParseInt(values[base+field], 10, 64)
			if err != nil {
				return "", err
			}
			if field >= 3 && actual.Sample == 0 {
				continue
			}
			if field >= 5 && actual.LoopLength <= 2 {
				// A disabled loop has no effective range regardless of its header start.
				continue
			}
			if want != observed[field] {
				return fmt.Sprintf("first mismatch at %+v frame %d channel %d: %s reference %d, BeatGlow %d",
					got.Position, got.Frame, channel+1, names[field], want, observed[field]), nil
			}
		}
	}
	return "", nil
}
