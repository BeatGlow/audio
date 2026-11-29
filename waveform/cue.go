package waveform

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/bits"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio"
)

const maxCUESheet = 1 << 20

// ErrCUETrack indicates a missing or invalid audio track in a CUE sheet.
var ErrCUETrack = errors.New("waveform: invalid CUE audio track")

// WaveFormCUE measures an AUDIO track from the FLAC file named by its FILE
// directive. Paths are relative to the sheet in library. INDEX 01 starts the
// range and the next track's INDEX 01 in the same FILE ends it. The last track
// in each FILE ends at EOF. CUE positions use 75 sectors per second.
// WaveFormCUE opens and closes both the sheet and its referenced file.
// A nil context returns [audio.ErrNilContext].
func WaveFormCUE(ctx context.Context, library fs.FS, sheetPath string, trackNumber int, options Options) ([][Channels]float32, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := checkCUELibrary(ctx, library); err != nil {
		return nil, err
	}
	if trackNumber < 1 || trackNumber > 99 {
		return nil, fmt.Errorf("%w: track number %d", ErrCUETrack, trackNumber)
	}
	options, err := options.fileOptions()
	if err != nil {
		return nil, err
	}
	tracks, err := readCUESheet(ctx, library, sheetPath)
	if err != nil {
		return nil, err
	}
	for i, track := range tracks {
		if track.number != trackNumber || !track.audio {
			continue
		}
		file, err := openCUEWaveform(ctx, library, sheetPath, track.name, options.SampleRate)
		if err != nil {
			return nil, err
		}
		defer file.close()
		return file.measure(ctx, track.start, cueTrackEnd(tracks, i), options.Points)
	}
	return nil, fmt.Errorf("%w: no AUDIO track %02d", ErrCUETrack, trackNumber)
}

// WaveFormsCUE returns the waveforms of all AUDIO tracks, keyed by CUE track
// number. It uses the same INDEX 01 ranges as WaveFormCUE and decodes each FILE
// group in one forward pass. It opens and closes the sheet and each FLAC used
// by an AUDIO track. A sheet without AUDIO tracks returns ErrCUETrack.
// A nil context returns [audio.ErrNilContext].
func WaveFormsCUE(ctx context.Context, library fs.FS, sheetPath string, options Options) (map[int][][Channels]float32, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := checkCUELibrary(ctx, library); err != nil {
		return nil, err
	}
	options, err := options.fileOptions()
	if err != nil {
		return nil, err
	}
	tracks, err := readCUESheet(ctx, library, sheetPath)
	if err != nil {
		return nil, err
	}
	waveforms := make(map[int][][Channels]float32, len(tracks))
	for len(tracks) > 0 {
		end := 1
		for end < len(tracks) && tracks[end].fileID == tracks[0].fileID {
			end++
		}
		if err := measureCUEGroup(ctx, library, sheetPath, tracks[:end], waveforms, options); err != nil {
			return nil, err
		}
		tracks = tracks[end:]
	}
	if len(waveforms) == 0 {
		return nil, fmt.Errorf("%w: no AUDIO tracks", ErrCUETrack)
	}
	return waveforms, nil
}

func measureCUEGroup(ctx context.Context, library fs.FS, sheetPath string, tracks []cueTrack, waveforms map[int][][Channels]float32, options Options) error {
	for len(tracks) > 0 && !tracks[0].audio {
		tracks = tracks[1:]
	}
	if len(tracks) == 0 {
		return nil
	}
	file, err := openCUEWaveform(ctx, library, sheetPath, tracks[0].name, options.SampleRate)
	if err != nil {
		return err
	}
	defer file.close()
	for i, track := range tracks {
		if !track.audio {
			continue
		}
		points, err := file.measure(ctx, track.start, cueTrackEnd(tracks, i), options.Points)
		if err != nil {
			return fmt.Errorf("CUE track %02d: %w", track.number, err)
		}
		waveforms[track.number] = points
	}
	return nil
}

func checkCUELibrary(ctx context.Context, library fs.FS) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if library == nil {
		return fmt.Errorf("%w: missing library filesystem", ErrCUETrack)
	}
	return nil
}

type cueTrack struct {
	name           string
	fileID, number int
	audio          bool
	start          int64
}

func cueTrackEnd(tracks []cueTrack, i int) int64 {
	if i+1 < len(tracks) && tracks[i+1].fileID == tracks[i].fileID {
		return tracks[i+1].start
	}
	return -1
}

func readCUESheet(ctx context.Context, library fs.FS, sheetPath string) ([]cueTrack, error) {
	sheet, err := library.Open(sheetPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sheet.Close() }()
	return readCUE(ctx, sheet)
}

func readCUE(ctx context.Context, source io.Reader) ([]cueTrack, error) {
	limited := &io.LimitedReader{
		R: source,
		N: maxCUESheet + 1,
	}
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
			// A pregap can be indexed in the previous file. Preserve its
			// pending track until INDEX 01 assigns the actual source.
			if current != nil && current.start >= 0 {
				current = nil
			}
		case "TRACK":
			if name == "" || len(fields) != 3 {
				return nil, invalid()
			}
			number, err := strconv.Atoi(fields[1])
			if err != nil || number < 1 || number > 99 || seen[number] {
				return nil, invalid()
			}
			seen[number] = true
			tracks = append(tracks, cueTrack{
				number: number,
				audio:  strings.EqualFold(fields[2], "AUDIO"),
				start:  -1,
			})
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
			current.name, current.fileID = name, fileID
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

type cueWaveformFile struct {
	input     fs.File
	cursor    waveformCursor
	rate      int64
	total     int64
	haveTotal bool
}

func openCUEWaveform(ctx context.Context, library fs.FS, sheetPath, fileName string, sampleRate int) (*cueWaveformFile, error) {
	name := strings.ReplaceAll(cueReferenceName(fileName), "\\", "/")
	filePath := path.Join(path.Dir(sheetPath), name)
	if path.IsAbs(name) || strings.Contains(name, ":") || !fs.ValidPath(filePath) || !strings.EqualFold(path.Ext(name), ".flac") {
		return nil, fmt.Errorf("%w: invalid FLAC path %q", ErrCUETrack, fileName)
	}
	input, err := library.Open(filePath)
	if err != nil {
		return nil, err
	}
	decoder, err := openDecoder(ctx, input, sampleRate)
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	var total int64
	known := false
	if counter, ok := decoder.(audio.FrameCounter); ok {
		total, known = counter.FrameCount()
	}
	return &cueWaveformFile{
		input:     input,
		cursor:    newWaveformCursor(decoder),
		rate:      int64(decoder.PCMFormat().RateHz),
		total:     total,
		haveTotal: known,
	}, nil
}

func (f *cueWaveformFile) close() {
	_ = f.cursor.decoder.Close()
	_ = f.input.Close()
}

func (f *cueWaveformFile) measure(ctx context.Context, start, end int64, points int) ([][Channels]float32, error) {
	startFrame, ok := cueFrame(start, f.rate)
	if !ok {
		return nil, fmt.Errorf("%w: track start overflows the PCM timeline", ErrCUETrack)
	}
	count := int64(-1)
	if end >= 0 {
		endFrame, ok := cueFrame(end, f.rate)
		if !ok {
			return nil, fmt.Errorf("%w: track end overflows the PCM timeline", ErrCUETrack)
		}
		count = endFrame - startFrame
	}
	if f.haveTotal && (startFrame >= f.total || count > f.total-startFrame) {
		return nil, io.ErrUnexpectedEOF
	}
	return f.cursor.measure(ctx, startFrame, count, points)
}

func cueFrame(sector, rate int64) (int64, bool) {
	hi, lo := bits.Mul64(uint64(sector), uint64(rate))
	if hi >= 75 {
		return 0, false
	}
	frame, _ := bits.Div64(hi, lo, 75)
	return int64(frame), frame <= math.MaxInt64
}
