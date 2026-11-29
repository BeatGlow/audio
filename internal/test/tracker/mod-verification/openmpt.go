package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

type rowAnchor struct {
	Frame      int64
	Order, Row int
}

func openMPTRows(dir string, id, rate int, actual []tick) (string, error) {
	if len(actual) == 0 {
		return "no playable rows", nil
	}
	path := filepath.Join(dir, fmt.Sprintf("%d-%d.csv", id, rate))
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	reader := csv.NewReader(file)
	header, err := reader.Read()
	if err != nil {
		return "", err
	}
	if len(header) != 6 || header[0] != "frame" || header[3] != "row" {
		return "", fmt.Errorf("%s: invalid OpenMPT row trace", path)
	}
	var prior rowAnchor
	var havePrior bool
	next := func() (rowAnchor, error) {
		for {
			record, err := reader.Read()
			if err != nil {
				return rowAnchor{}, err
			}
			frame, e1 := strconv.ParseInt(record[0], 10, 64)
			order, e2 := strconv.Atoi(record[1])
			row, e3 := strconv.Atoi(record[3])
			if e1 != nil || e2 != nil || e3 != nil {
				return rowAnchor{}, fmt.Errorf("%s: non-integer OpenMPT row", path)
			}
			if !havePrior || prior.Order != order || prior.Row != row {
				prior = rowAnchor{
					frame,
					order,
					row,
				}
				havePrior = true
				return prior, nil
			}
			// The capture logs tempo/speed updates within a row too.
		}
	}
	var compared int
	var maxDrift int64
	var firstDrift string
	for _, t := range actual {
		if t.Position.Tick != 0 {
			continue
		}
		ref, err := next()
		if err == io.EOF {
			return fmt.Sprintf("reference ended after %d comparable rows", compared), nil
		}
		if err != nil {
			return "", err
		}
		if t.Position.Order != ref.Order || t.Position.Row != ref.Row {
			return fmt.Sprintf("first row-flow difference after %d rows: reference order %d row %d at %d, BeatGlow %+v at %d",
				compared, ref.Order, ref.Row, ref.Frame, t.Position, t.Frame), nil
		}
		drift := t.Frame - ref.Frame
		if drift != 0 && firstDrift == "" {
			firstDrift = fmt.Sprintf("first frame drift %+d at order %d row %d", drift, ref.Order, ref.Row)
		}
		maxDrift = max(maxDrift, drift, -drift)
		compared++
	}
	if firstDrift == "" {
		return fmt.Sprintf("%d row positions and frames match", compared), nil
	}
	return fmt.Sprintf("%d row positions match, %s, max frame drift %d", compared, firstDrift, maxDrift), nil
}
