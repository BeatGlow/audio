package cdda

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/BeatGlow/audio/cue"
)

// SectorBytes is the size of one audio sector, 588 stereo frames of 16-bit
// samples.
const SectorBytes = sectorBytes

// SectorFrames is the number of stereo frames in a sector.
const SectorFrames = framesPerSector

// Track is a stretch of audio sectors of a disc.
type Track struct {
	// Number is the track number, or zero for the audio before the first
	// track.
	Number int

	Start   int64 // First sector, in the units of Read.
	Sectors int64

	// Read fills dst with whole sectors of little-endian stereo samples,
	// starting at sector. It is safe for concurrent use only if the device
	// is.
	Read func(dst []byte, sector int64) error
}

func tracksOf(extents []extent) []Track {
	tracks := make([]Track, len(extents))
	for i, e := range extents {
		tracks[i] = Track{Number: e.number, Start: e.start, Sectors: e.sectors, Read: e.read}
	}
	return tracks
}

// isDevice reports whether file is an optical drive that can read audio.
func isDevice(file *os.File) bool { return file != nil && isCDDevice(file) }

// deviceTracks reads the table of contents of a drive. The tracks read
// audio from the drive through file, which the caller keeps open. Data
// tracks are left out.
func deviceTracks(file *os.File) ([]Track, error) {
	toc, err := readDeviceTOC(file)
	if err != nil {
		return nil, err
	}
	return ParseTOC(toc, func(dst []byte, sector int64) error {
		return readDeviceAudio(file, dst, sector)
	})
}

// ParseTOC reads the audio tracks of an MMC raw table of contents. A gap
// before the first track appears as track zero.
func ParseTOC(toc []byte, read func(dst []byte, sector int64) error) ([]Track, error) {
	extents, err := parseTOC(toc, read)
	if err != nil {
		return nil, err
	}
	return tracksOf(extents), nil
}

// imageSheetTracks reads the audio tracks of a CUE sheet. open opens a file the
// sheet names, such as a BIN file, given its path relative to the sheet. The
// returned closer closes the files that open returned.
func imageSheetTracks(ctx context.Context, sheet io.Reader, open func(name string) (io.ReadSeeker, error)) ([]Track, io.Closer, error) {
	tracks, err := cue.Parse(ctx, sheet)
	if err != nil {
		return nil, nil, err
	}
	files := imageFiles{
		files: make(map[int]imageFile),
		opener: func(name string) (io.ReaderAt, int64, io.Closer, error) {
			rs, err := open(name)
			if err != nil {
				return nil, 0, nil, err
			}
			size, err := rs.Seek(0, io.SeekEnd)
			if err != nil {
				return nil, 0, nil, closeAfter(rs, err)
			}
			var closer io.Closer = nopCloser{}
			if c, ok := rs.(io.Closer); ok {
				closer = c
			}
			if at, ok := rs.(io.ReaderAt); ok {
				return at, size, closer, nil
			}
			return &seekReaderAt{rs: rs}, size, closer, nil
		},
	}
	extents, err := imageTracks(ctx, tracks, &files)
	if err != nil {
		return nil, nil, joinClose(err, files.close())
	}
	return tracksOf(extents), closerFunc(files.close), nil
}

func closeAfter(rs io.ReadSeeker, err error) error {
	if c, ok := rs.(io.Closer); ok {
		return joinClose(err, c.Close())
	}
	return err
}

func joinClose(err, closeErr error) error { return errors.Join(err, closeErr) }

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// seekReaderAt reads at any offset from a seekable file.
type seekReaderAt struct {
	mu sync.Mutex
	rs io.ReadSeeker
}

func (s *seekReaderAt) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.rs.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(s.rs, p)
}

const (
	rate             = 44100
	sectorsPerSecond = 75
	framesPerSector  = rate / sectorsPerSecond
	bytesPerFrame    = 4
	sectorBytes      = framesPerSector * bytesPerFrame
)

type readSectors func(dst []byte, start int64) error

type extent struct {
	number         int
	start, sectors int64
	read           readSectors
}
