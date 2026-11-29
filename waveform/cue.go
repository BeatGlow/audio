package waveform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/bits"
	"path"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/cue"
)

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
		if track.Number != trackNumber || !track.Audio() {
			continue
		}
		file, err := openCUEWaveform(ctx, library, sheetPath, track.Index01.File, options.SampleRate)
		if err != nil {
			return nil, err
		}
		defer file.close()
		return file.measure(ctx, track.Index01.Sector, cueTrackEnd(tracks, i), options.Points)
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
		for end < len(tracks) && tracks[end].Index01.FileID == tracks[0].Index01.FileID {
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

func measureCUEGroup(ctx context.Context, library fs.FS, sheetPath string, tracks []cue.Track, waveforms map[int][][Channels]float32, options Options) error {
	for len(tracks) > 0 && !tracks[0].Audio() {
		tracks = tracks[1:]
	}
	if len(tracks) == 0 {
		return nil
	}
	file, err := openCUEWaveform(ctx, library, sheetPath, tracks[0].Index01.File, options.SampleRate)
	if err != nil {
		return err
	}
	defer file.close()
	for i, track := range tracks {
		if !track.Audio() {
			continue
		}
		points, err := file.measure(ctx, track.Index01.Sector, cueTrackEnd(tracks, i), options.Points)
		if err != nil {
			return fmt.Errorf("CUE track %02d: %w", track.Number, err)
		}
		waveforms[track.Number] = points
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

func cueTrackEnd(tracks []cue.Track, i int) int64 {
	if i+1 < len(tracks) && tracks[i+1].Index01.FileID == tracks[i].Index01.FileID {
		return tracks[i+1].Index01.Sector
	}
	return -1
}

func readCUESheet(ctx context.Context, library fs.FS, sheetPath string) ([]cue.Track, error) {
	sheet, err := library.Open(sheetPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sheet.Close() }()
	tracks, err := cue.Parse(ctx, sheet)
	if errors.Is(err, cue.ErrSheet) {
		err = fmt.Errorf("%w: %w", ErrCUETrack, err)
	}
	return tracks, err
}

type cueWaveformFile struct {
	input     fs.File
	cursor    waveformCursor
	rate      int64
	total     int64
	haveTotal bool
}

func openCUEWaveform(ctx context.Context, library fs.FS, sheetPath, fileName string, sampleRate int) (*cueWaveformFile, error) {
	name := strings.ReplaceAll(fileName, "\\", "/")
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
