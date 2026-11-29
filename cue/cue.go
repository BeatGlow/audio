// Package cue reads track positions from CUE sheets.
package cue

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxSheetSize = 1 << 20

// ErrSheet reports an invalid CUE sheet.
var ErrSheet = errors.New("cue: invalid sheet")

// Position identifies a sector within a FILE directive.
type Position struct {
	File     string
	FileType string
	FileID   int   // One-based FILE directive index.
	Sector   int64 // Zero-based offset at 75 sectors per second.
}

// Track describes a numbered CUE track.
type Track struct {
	Number  int
	Mode    string
	Index00 Position // The recorded pregap, if FileID is nonzero.
	Index01 Position // The program start.
}

// Audio reports whether the track uses the AUDIO mode.
func (t Track) Audio() bool { return t.Mode == "AUDIO" }

// Parse reads track starts in sheet order. ctx must be non-nil.
func Parse(ctx context.Context, source io.Reader) ([]Track, error) {
	limited := &io.LimitedReader{R: source, N: maxSheetSize + 1}
	scanner := bufio.NewScanner(limited)
	var tracks []Track
	var file Position
	var current *Track
	var seen [100]bool
	for line := 1; scanner.Scan(); line++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw := scanner.Text()
		if line == 1 {
			raw = strings.TrimPrefix(raw, "\ufeff")
		}
		raw = strings.TrimSpace(raw)
		fields := strings.Fields(raw)
		if len(fields) == 0 {
			continue
		}
		invalid := func() error { return fmt.Errorf("%w at line %d", ErrSheet, line) }
		switch strings.ToUpper(fields[0]) {
		case "FILE":
			name, fileType := parseFile(strings.TrimSpace(raw[len(fields[0]):]))
			if name == "" {
				return nil, invalid()
			}
			file = Position{
				File:     cueReferenceName(name),
				FileType: strings.ToUpper(fileType),
				FileID:   file.FileID + 1,
			}
			// A pregap can be indexed in the previous file.
			if current != nil && current.Index01.FileID != 0 {
				current = nil
			}
		case "TRACK":
			if file.FileID == 0 || len(fields) != 3 {
				return nil, invalid()
			}
			number, err := strconv.Atoi(fields[1])
			if err != nil || number < 1 || number > 99 || seen[number] {
				return nil, invalid()
			}
			seen[number] = true
			tracks = append(tracks, Track{Number: number, Mode: strings.ToUpper(fields[2])})
			current = &tracks[len(tracks)-1]
		case "INDEX":
			if len(fields) < 2 || current == nil {
				return nil, invalid()
			}
			switch fields[1] {
			case "00", "0":
				// Older sheets sometimes contain informal INDEX 00 entries.
				// Keep valid positions without requiring one for INDEX 01.
				if len(fields) == 3 && current.Index00.FileID == 0 {
					if sector := cueSector(fields[2]); sector >= 0 {
						current.Index00 = file
						current.Index00.Sector = sector
					}
				}
			case "01", "1":
				if len(fields) != 3 || current.Index01.FileID != 0 {
					return nil, invalid()
				}
				current.Index01 = file
				current.Index01.Sector = cueSector(fields[2])
				if current.Index01.Sector < 0 {
					return nil, invalid()
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSheet, err)
	}
	if limited.N == 0 {
		return nil, fmt.Errorf("%w: sheet exceeds %d bytes", ErrSheet, maxSheetSize)
	}
	for i, track := range tracks {
		start := track.Index01
		if start.FileID == 0 || i > 0 && start.FileID == tracks[i-1].Index01.FileID && start.Sector <= tracks[i-1].Index01.Sector {
			return nil, fmt.Errorf("%w: missing or out-of-order INDEX 01 for track %02d", ErrSheet, track.Number)
		}
	}
	return tracks, nil
}

func parseFile(value string) (name, fileType string) {
	if strings.HasPrefix(value, "\"") {
		name, rest, ok := strings.Cut(value[1:], "\"")
		if fields := strings.Fields(rest); ok && len(fields) == 1 {
			return name, fields[0]
		}
		return "", ""
	}
	fields := strings.Fields(value)
	if len(fields) != 2 {
		return "", ""
	}
	return fields[0], fields[1]
}

func cueSector(value string) int64 {
	pieces := strings.Split(value, ":")
	if len(pieces) != 3 {
		return -1
	}
	minutes, minErr := strconv.ParseUint(pieces[0], 10, 32)
	seconds, secErr := strconv.ParseUint(pieces[1], 10, 6)
	frames, frameErr := strconv.ParseUint(pieces[2], 10, 7)
	if minErr != nil || secErr != nil || frameErr != nil || seconds >= 60 || frames >= 75 {
		return -1
	}
	return int64((minutes*60+seconds)*75 + frames)
}

// cueReferenceName accepts UTF-8 and the Windows-1252 filenames used by
// older CUE writers. Only bytes 0x80 through 0x9f differ from their Unicode values.
// See https://www.unicode.org/Public/MAPPINGS/VENDORS/MICSFT/WINDOWS/CP1252.TXT.
func cueReferenceName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	windows1252 := [...]rune{
		0x20ac, 0, 0x201a, 0x0192, 0x201e, 0x2026, 0x2020, 0x2021,
		0x02c6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017d, 0,
		0, 0x2018, 0x2019, 0x201c, 0x201d, 0x2022, 0x2013, 0x2014,
		0x02dc, 0x2122, 0x0161, 0x203a, 0x0153, 0, 0x017e, 0x0178,
	}
	var decoded strings.Builder
	decoded.Grow(len(name))
	for i := range len(name) {
		symbol := rune(name[i])
		if symbol >= 0x80 && symbol <= 0x9f {
			symbol = windows1252[symbol-0x80]
			if symbol == 0 {
				return name
			}
		}
		decoded.WriteRune(symbol)
	}
	return decoded.String()
}
