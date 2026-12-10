package main

import (
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
)

func usesOpenMPTOracle(filename string) bool {
	return filename == "PatLoop-Break.mod" || filename == "PTSwapEmpty.mod"
}

func verifyOpenMPTFixture(out io.Writer, dir string, entry archiveModule, rate int, got result) error {
	if got.Final != io.EOF.Error() {
		return fmt.Errorf("%d Hz: stops with %s", rate, got.Final)
	}
	stem := filepath.Join(dir, fmt.Sprintf("%d-%d", entry.ID, rate))
	referenceRows, err := readOpenMPTFixtureRows(stem + ".csv")
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(stem + ".raw")
	if err != nil {
		return err
	}
	if len(raw) == 0 || len(raw)%4 != 0 {
		return fmt.Errorf("%s.raw: incomplete stereo PCM", stem)
	}
	referencePCM := make([]float32, len(raw)/2)
	for i := range referencePCM {
		referencePCM[i] = float32(int16(binary.LittleEndian.Uint16(raw[2*i:]))) / 32768
	}
	actualRows := rowAnchors(got.Ticks)
	switch entry.Filename {
	case "PatLoop-Break.mod":
		err = checkPatternBreakLoop(referenceRows, referencePCM, actualRows, got.Samples)
	case "PTSwapEmpty.mod":
		err = errors.Join(checkStereoClaps("OpenMPT", referenceRows, referencePCM), checkStereoClaps("BeatGlow", actualRows, got.Samples))
	default:
		return fmt.Errorf("no OpenMPT fixture oracle for %s", entry.Filename)
	}
	if err != nil {
		return fmt.Errorf("%d Hz: %w", rate, err)
	}
	_, err = fmt.Fprintln(out, "    OpenMPT fixture behavior matches")
	return err
}

func readOpenMPTFixtureRows(path string) ([]verify.RowAnchor, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	rows := csv.NewReader(file)
	rows.FieldsPerRecord = 6
	header, err := rows.Read()
	if err != nil || header[0] != "frame" || header[3] != "row" {
		return nil, fmt.Errorf("%s: invalid OpenMPT row trace", path)
	}
	var anchors []verify.RowAnchor
	for {
		fields, err := rows.Read()
		if err == io.EOF {
			return anchors, nil
		}
		if err != nil {
			return nil, err
		}
		frame, errFrame := strconv.ParseInt(fields[0], 10, 64)
		order, errOrder := strconv.Atoi(fields[1])
		row, errRow := strconv.Atoi(fields[3])
		if frame < 0 || order < 0 || row < 0 || errors.Join(errFrame, errOrder, errRow) != nil {
			return nil, fmt.Errorf("%s: invalid OpenMPT row %v", path, fields)
		}
		if len(anchors) > 0 {
			prior := anchors[len(anchors)-1]
			if order == prior.Order && row == prior.Row {
				continue
			}
			if frame <= prior.Frame {
				return nil, fmt.Errorf("%s: non-increasing OpenMPT row frame %d", path, frame)
			}
		}
		anchors = append(anchors, verify.RowAnchor{Frame: frame, Order: order, Row: row})
	}
}

func checkPatternBreakLoop(reference []verify.RowAnchor, referencePCM []float32, actual []verify.RowAnchor, pcm []float32) error {
	for i := range min(len(reference), len(actual)) {
		want, got := reference[i], actual[i]
		if want.Order != got.Order || want.Row != got.Row {
			return fmt.Errorf("pattern loop visit %d is order %d row %d, want order %d row %d",
				i+1, got.Order, got.Row, want.Order, want.Row)
		}
	}
	if len(reference) != len(actual) {
		return fmt.Errorf("pattern loop played %d rows, want %d", len(actual), len(reference))
	}
	var bursts int
	for i, row := range actual[:max(0, len(actual)-1)] {
		if row.Order != 0 || row.Row != 2 && row.Row != 8 {
			continue
		}
		if !audibleRow(referencePCM, reference[i].Frame, reference[i+1].Frame) || !audibleRow(pcm, row.Frame, actual[i+1].Frame) {
			return fmt.Errorf("pattern loop visit %d did not play its expected audio", i+1)
		}
		bursts++
	}
	if bursts != 3 {
		return fmt.Errorf("pattern loop produced %d audible bursts, want 3", bursts)
	}
	return nil
}

func audibleRow(pcm []float32, start, end int64) bool {
	if start < 0 || end <= start || end > int64(len(pcm)/2) {
		return false
	}
	var energy float64
	for _, sample := range pcm[2*start : 2*end] {
		x := float64(sample)
		energy += x * x
	}
	return math.Sqrt(energy/float64(2*(end-start))) >= .01
}

func checkStereoClaps(name string, rows []verify.RowAnchor, pcm []float32) error {
	var claps int
	for i, row := range rows[:max(0, len(rows)-2)] {
		if row.Order != 0 || row.Row%4 != 1 {
			continue
		}
		start, end := row.Frame, rows[i+2].Frame
		if start < 0 || end <= start || end > int64(len(pcm)/2) {
			return fmt.Errorf("%s: incomplete clap at row %d", name, row.Row)
		}
		var left, right, cross, squaredError float64
		for frame := start; frame < end; frame++ {
			l, r := float64(pcm[2*frame]), float64(pcm[2*frame+1])
			left += l * l
			right += r * r
			cross += l * r
			squaredError += (l - r) * (l - r)
		}
		frames := float64(end - start)
		if min(left, right) < .01*.01*frames {
			return fmt.Errorf("%s: missing channel at clap row %d", name, row.Row)
		}
		rms, correlation := math.Sqrt(squaredError/frames), cross/math.Sqrt(left*right)
		if rms > .025 || correlation < .94 {
			return fmt.Errorf("%s: stereo clap mismatch at row %d (RMS %.5f, correlation %.5f)", name, row.Row, rms, correlation)
		}
		claps++
	}
	if claps != 16 {
		return fmt.Errorf("%s: played %d stereo claps, want 16", name, claps)
	}
	return nil
}

func compareCapturedPrefix(dir string, id, rate, delay int, samples []float32) (verify.PCMComparison, error) {
	name := filepath.Join(dir, fmt.Sprintf("%d-%d.raw", id, rate))
	raw, err := os.ReadFile(name)
	if err != nil {
		return verify.PCMComparison{}, err
	}
	frames := min(len(samples)/2, max(0, len(raw)/4-delay))
	return verify.CompareSamples(raw, name, rate, delay, samples[:2*frames])
}
