package verify

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

type rowAnchor struct {
	frame      int64
	order, row int
}

// CompareOpenMPTRows compares the row progression and frame drift in an
// OpenMPT capture. OpenMPT may write several observations for a logical row.
func CompareOpenMPTRows(source io.Reader, actual []Tick) (string, error) {
	return CompareRows(source, actual, "OpenMPT")
}

// CompareRows compares the order, row and output-frame positions stored in a reference CSV.
func CompareRows(source io.Reader, actual []Tick, reference string) (string, error) {
	r := csv.NewReader(source)
	header, err := r.Read()
	if err != nil || len(header) != 6 || header[0] != "frame" || header[3] != "row" {
		return "", fmt.Errorf("invalid %s row trace header", reference)
	}
	var prior rowAnchor
	var havePrior bool
	next := func() (rowAnchor, error) {
		for {
			fields, err := r.Read()
			if err != nil {
				return rowAnchor{}, err
			}
			frame, frameErr := strconv.ParseInt(fields[0], 10, 64)
			order, orderErr := strconv.Atoi(fields[1])
			row, rowErr := strconv.Atoi(fields[3])
			if frameErr != nil || orderErr != nil || rowErr != nil {
				return rowAnchor{}, fmt.Errorf("invalid %s row record %v", reference, fields)
			}
			if !havePrior || prior.order != order || prior.row != row {
				prior, havePrior = rowAnchor{
					frame,
					order,
					row,
				}, true
				return prior, nil
			}
		}
	}
	var compared int
	var maxDrift int64
	lastOrder, lastRow := -1, -1
	for _, tick := range actual {
		if tick.Index != 0 || tick.Order == lastOrder && tick.Row == lastRow {
			continue
		}
		lastOrder, lastRow = tick.Order, tick.Row
		ref, err := next()
		if err == io.EOF {
			return fmt.Sprintf("%s ended after %d comparable rows, max drift %d frames", reference, compared, maxDrift), nil
		}
		if err != nil {
			return "", err
		}
		if tick.Order != ref.order || tick.Row != ref.row {
			return fmt.Sprintf("first flow difference after %d rows, max drift %d frames; %s order %d row %d at %d, BeatGlow order %d row %d at %d",
				compared, maxDrift, reference, ref.order, ref.row, ref.frame, tick.Order, tick.Row, tick.Frame), nil
		}
		drift := tick.Frame - ref.frame
		maxDrift = max(maxDrift, drift, -drift)
		compared++
	}
	if extra, err := next(); err == nil {
		return fmt.Sprintf("BeatGlow ended after %d matching rows, max drift %d frames; %s continued at order %d row %d",
			compared, maxDrift, reference, extra.order, extra.row), nil
	} else if err != io.EOF {
		return "", err
	}
	return fmt.Sprintf("%d matching rows, max drift %d frames", compared, maxDrift), nil
}

type RowAnchor struct {
	Frame      int64
	Order, Row int
}

func OpenMPTRows(dir string, id, rate int, actual []RowAnchor) (string, error) {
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
	var prior RowAnchor
	var havePrior bool
	next := func() (RowAnchor, error) {
		for {
			record, err := reader.Read()
			if err != nil {
				return RowAnchor{}, err
			}
			frame, e1 := strconv.ParseInt(record[0], 10, 64)
			order, e2 := strconv.Atoi(record[1])
			row, e3 := strconv.Atoi(record[3])
			if e1 != nil || e2 != nil || e3 != nil {
				return RowAnchor{}, fmt.Errorf("%s: non-integer OpenMPT row", path)
			}
			if !havePrior || prior.Order != order || prior.Row != row {
				prior = RowAnchor{frame, order, row}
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
		ref, err := next()
		if err == io.EOF {
			return fmt.Sprintf("reference ended after %d comparable rows", compared), nil
		}
		if err != nil {
			return "", err
		}
		if t.Order != ref.Order || t.Row != ref.Row {
			return fmt.Sprintf("first row-flow difference after %d rows: reference order %d row %d at %d, BeatGlow order %d row %d at %d",
				compared, ref.Order, ref.Row, ref.Frame, t.Order, t.Row, t.Frame), nil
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
