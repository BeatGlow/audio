package audio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/codec/flac"
)

const maxCUESheet = 1 << 20

// ErrCUETrack indicates a missing or invalid audio track in a CUE sheet.
var ErrCUETrack = errors.New("invalid CUE audio track")

// WaveFormCUE measures an AUDIO track from the FLAC file named by its FILE
// directive. Paths are relative to the sheet in library. INDEX 01 starts the
// range and the next track's INDEX 01 in the same FILE ends it. The last track
// in each FILE ends at EOF. CUE positions use 75 sectors per second.
// WaveFormCUE opens and closes both the sheet and its referenced file.
func WaveFormCUE(ctx context.Context, library fs.FS, sheetPath string, trackNumber int) ([][2]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if library == nil {
		return nil, fmt.Errorf("%w: missing library filesystem", ErrCUETrack)
	}
	if trackNumber < 1 || trackNumber > 99 {
		return nil, fmt.Errorf("%w: track number %d", ErrCUETrack, trackNumber)
	}
	sheet, err := library.Open(sheetPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sheet.Close() }()
	tracks, err := readCUE(ctx, sheet)
	if err != nil {
		return nil, err
	}
	for i, track := range tracks {
		if track.number != trackNumber || !track.audio {
			continue
		}
		end := int64(-1)
		if i+1 < len(tracks) && tracks[i+1].fileID == track.fileID {
			end = tracks[i+1].start
		}
		return waveFormCUETrack(ctx, library, sheetPath, track, end)
	}
	return nil, fmt.Errorf("%w: no AUDIO track %02d", ErrCUETrack, trackNumber)
}

type cueTrack struct {
	name           string
	fileID, number int
	audio          bool
	start          int64
}

func readCUE(ctx context.Context, source io.Reader) ([]cueTrack, error) {
	limited := &io.LimitedReader{R: source, N: maxCUESheet + 1}
	scanner := bufio.NewScanner(limited)
	var tracks []cueTrack
	var name string
	var fileID int
	var current *cueTrack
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
		invalid := func() error { return fmt.Errorf("%w at line %d", ErrCUETrack, line) }
		switch strings.ToUpper(fields[0]) {
		case "FILE":
			name = cueFileName(strings.TrimSpace(raw[len(fields[0]):]))
			if name == "" {
				return nil, invalid()
			}
			fileID++
			current = nil
		case "TRACK":
			if name == "" || len(fields) != 3 {
				return nil, invalid()
			}
			number, err := strconv.Atoi(fields[1])
			if err != nil || number < 1 || number > 99 || seen[number] {
				return nil, invalid()
			}
			seen[number] = true
			tracks = append(tracks, cueTrack{name, fileID, number, strings.EqualFold(fields[2], "AUDIO"), -1})
			current = &tracks[len(tracks)-1]
		case "INDEX":
			if len(fields) < 2 || current == nil {
				return nil, invalid()
			}
			if fields[1] != "01" && fields[1] != "1" {
				continue
			}
			if len(fields) != 3 || current.start >= 0 {
				return nil, invalid()
			}
			current.start = cueSector(fields[2])
			if current.start < 0 {
				return nil, invalid()
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCUETrack, err)
	}
	if limited.N == 0 {
		return nil, fmt.Errorf("%w: sheet exceeds %d bytes", ErrCUETrack, maxCUESheet)
	}
	for i, track := range tracks {
		if track.start < 0 || i > 0 && track.fileID == tracks[i-1].fileID && track.start <= tracks[i-1].start {
			return nil, fmt.Errorf("%w: missing or out-of-order INDEX 01 for track %02d", ErrCUETrack, track.number)
		}
	}
	return tracks, nil
}

func cueFileName(value string) string {
	if strings.HasPrefix(value, "\"") {
		name, rest, ok := strings.Cut(value[1:], "\"")
		if ok && len(strings.Fields(rest)) == 1 {
			return name
		}
		return ""
	}
	fields := strings.Fields(value)
	if len(fields) != 2 {
		return ""
	}
	return fields[0]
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

func waveFormCUETrack(ctx context.Context, library fs.FS, sheetPath string, track cueTrack, end int64) ([][2]float32, error) {
	name := strings.ReplaceAll(track.name, "\\", "/")
	filePath := path.Join(path.Dir(sheetPath), name)
	if path.IsAbs(name) || strings.Contains(name, ":") || !fs.ValidPath(filePath) || !strings.EqualFold(path.Ext(name), ".flac") {
		return nil, fmt.Errorf("%w: invalid FLAC path %q", ErrCUETrack, track.name)
	}
	input, err := library.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = input.Close() }()
	decoder, err := flac.Open(ctx, input)
	if err != nil {
		return nil, err
	}
	defer func() { _ = decoder.Close() }()
	rate := int64(decoder.PCMFormat().RateHz)
	startFrame := cueFrame(track.start, rate)
	count := int64(-1)
	if end >= 0 {
		count = cueFrame(end, rate) - startFrame
	}
	if total, known := decoder.FrameCount(); known && (startFrame >= total || count > total-startFrame) {
		return nil, io.ErrUnexpectedEOF
	}
	return measureWaveform(ctx, decoder, startFrame, count)
}

func cueFrame(sector, rate int64) int64 {
	return sector/75*rate + sector%75*rate/75
}
