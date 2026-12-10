package cdda

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/BeatGlow/audio/cue"
	"github.com/BeatGlow/audio/media"
)

type imageFile struct {
	file    io.ReaderAt
	closer  io.Closer
	sectors int64
}

func (f imageFile) read(dst []byte, sector int64) error {
	n, err := f.file.ReadAt(dst, sector*sectorBytes)
	if n != len(dst) && errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// fileOpener opens a BIN file of a sheet by its validated path and reports
// its size.
type fileOpener func(path string) (file io.ReaderAt, size int64, closer io.Closer, err error)

type imageFiles struct {
	opener fileOpener
	files  map[int]imageFile
}

func (f *imageFiles) close() error {
	var err error
	for _, file := range f.files {
		err = errors.Join(err, file.closer.Close())
	}
	return err
}

func (f *imageFiles) open(pos cue.Position) (imageFile, error) {
	if file, ok := f.files[pos.FileID]; ok {
		return file, nil
	}
	if pos.FileType != "BINARY" {
		return imageFile{}, fmt.Errorf("%w: CUE audio needs a BINARY file, got %s", media.ErrUnsupported, pos.FileType)
	}
	name := path.Clean(strings.ReplaceAll(pos.File, "\\", "/"))
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, ":") {
		return imageFile{}, fmt.Errorf("%w: invalid BIN path %q", cue.ErrSheet, pos.File)
	}
	file, size, closer, err := f.opener(filepath.FromSlash(name))
	if err != nil {
		return imageFile{}, err
	}
	if size%sectorBytes != 0 {
		err := fmt.Errorf("%w: %q does not contain whole 2352-byte sectors", cue.ErrSheet, pos.File)
		return imageFile{}, errors.Join(err, closer.Close())
	}
	part := imageFile{file: file, closer: closer, sectors: size / sectorBytes}
	f.files[pos.FileID] = part
	return part, nil
}

func imageTracks(ctx context.Context, tracks []cue.Track, files *imageFiles) ([]extent, error) {
	// A FILE with audio must use 2352-byte sectors throughout.
	incompatible := make(map[int]bool)
	for i, track := range tracks {
		if i > 0 && track.Number <= tracks[i-1].Number {
			return nil, fmt.Errorf("%w: unexpected track number %d", cue.ErrSheet, track.Number)
		}
		switch track.Mode {
		case "AUDIO", "MODE1/2352", "MODE2/2352", "CDI/2352":
		default:
			incompatible[track.Index01.FileID] = true
		}
	}
	var output []extent
	for i, track := range tracks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !track.Audio() {
			continue
		}
		pos := track.Index01
		if incompatible[pos.FileID] {
			return nil, fmt.Errorf("%w: mixed sector sizes in %q", cue.ErrSheet, pos.File)
		}
		file, err := files.open(pos)
		if err != nil {
			return nil, err
		}
		end := file.sectors
		if i+1 < len(tracks) {
			next := tracks[i+1]
			boundary := next.Index01
			if !next.Audio() && next.Index00.FileID == pos.FileID {
				boundary = next.Index00
			}
			if boundary.FileID == pos.FileID {
				end = boundary.Sector
			}
		}
		if end <= pos.Sector || end > file.sectors {
			return nil, fmt.Errorf("%w: track %d lies outside %q", cue.ErrSheet, track.Number, pos.File)
		}
		if track.Number == 1 {
			pregap, err := imagePregap(track, file, files)
			if err != nil {
				return nil, err
			}
			if pregap.sectors > 0 {
				output = append(output, pregap)
			}
		}
		output = append(output, extent{
			number:  track.Number,
			start:   pos.Sector,
			sectors: end - pos.Sector,
			read:    file.read,
		})
	}
	return output, nil
}

func imagePregap(track cue.Track, file imageFile, files *imageFiles) (extent, error) {
	start, end := int64(0), track.Index01.Sector
	if pos := track.Index00; pos.FileID != 0 {
		start = pos.Sector
		if pos.FileID != track.Index01.FileID {
			var err error
			file, err = files.open(pos)
			if err != nil {
				return extent{}, err
			}
			end = file.sectors
		}
	}
	if start > end {
		return extent{}, fmt.Errorf("%w: INDEX 00 follows INDEX 01 for track 1", cue.ErrSheet)
	}
	return extent{start: start, sectors: end - start, read: file.read}, nil
}
