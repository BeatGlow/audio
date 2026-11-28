package verify

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
)

type rowAnchor struct {
	frame      int64
	order, row int
}

// CompareOpenMPTRows compares the row progression and frame drift in an
// OpenMPT capture. OpenMPT may write several observations for a logical row.
func CompareOpenMPTRows(source io.Reader, actual []Tick) (string, error) {
	r := csv.NewReader(source)
	header, err := r.Read()
	if err != nil || len(header) != 6 || header[0] != "frame" || header[3] != "row" {
		return "", fmt.Errorf("invalid OpenMPT row trace header")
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
				return rowAnchor{}, fmt.Errorf("invalid OpenMPT row record %v", fields)
			}
			if !havePrior || prior.order != order || prior.row != row {
				prior, havePrior = rowAnchor{frame, order, row}, true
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
			return fmt.Sprintf("OpenMPT ended after %d comparable rows, max drift %d frames", compared, maxDrift), nil
		}
		if err != nil {
			return "", err
		}
		if tick.Order != ref.order || tick.Row != ref.row {
			return fmt.Sprintf("first flow difference after %d rows, max drift %d frames; OpenMPT order %d row %d at %d, BeatGlow order %d row %d at %d",
				compared, maxDrift, ref.order, ref.row, ref.frame, tick.Order, tick.Row, tick.Frame), nil
		}
		drift := tick.Frame - ref.frame
		maxDrift = max(maxDrift, drift, -drift)
		compared++
	}
	return fmt.Sprintf("%d matching rows, max drift %d frames", compared, maxDrift), nil
}
