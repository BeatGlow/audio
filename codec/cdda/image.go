package cdda

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/cue"
)

type imageFile struct {
	file    *os.File
	sectors int64
}

func (f imageFile) read(dst []byte, sector int64) error {
	n, err := f.file.ReadAt(dst, sector*sectorBytes)
	if n != len(dst) && errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

type imageFiles struct {
	root  *os.Root
	files map[int]imageFile
}

func (f *imageFiles) close() error {
	var err error
	for _, file := range f.files {
		err = errors.Join(err, file.file.Close())
	}
	return err
}

func (f *imageFiles) open(pos cue.Position) (imageFile, error) {
	if file, ok := f.files[pos.FileID]; ok {
		return file, nil
	}
	if pos.FileType != "BINARY" {
		return imageFile{}, fmt.Errorf("%w: CUE audio needs a BINARY file, got %s", audio.ErrUnsupportedFormat, pos.FileType)
	}
	name := path.Clean(strings.ReplaceAll(pos.File, "\\", "/"))
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, ":") {
		return imageFile{}, fmt.Errorf("%w: invalid BIN path %q", cue.ErrSheet, pos.File)
	}
	path := filepath.FromSlash(name)
	info, err := f.root.Stat(path)
	if err != nil {
		return imageFile{}, err
	}
	if !info.Mode().IsRegular() {
		return imageFile{}, fmt.Errorf("%w: %q is not a regular BIN file", cue.ErrSheet, pos.File)
	}
	file, err := f.root.Open(path)
	if err != nil {
		return imageFile{}, err
	}
	info, err = file.Stat()
	if err != nil {
		return imageFile{}, errors.Join(err, file.Close())
	}
	if !info.Mode().IsRegular() || info.Size()%sectorBytes != 0 {
		err := fmt.Errorf("%w: %q does not contain whole 2352-byte sectors", cue.ErrSheet, pos.File)
		return imageFile{}, errors.Join(err, file.Close())
	}
	part := imageFile{file: file, sectors: info.Size() / sectorBytes}
	f.files[pos.FileID] = part
	return part, nil
}

func openImage(ctx context.Context, input io.Reader, config audio.DecodeConfig) (audio.DecodeBackend, error) {
	sheet, ok := input.(*os.File)
	if !ok {
		return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
	}
	tracks, err := cue.Parse(ctx, sheet)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	root, err := os.OpenRoot(filepath.Dir(sheet.Name()))
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	defer func() { _ = root.Close() }()
	files := imageFiles{root: root, files: make(map[int]imageFile)}
	extents, err := imageTracks(ctx, tracks, &files)
	if err != nil {
		return audio.DecodeBackend{}, errors.Join(err, files.close())
	}
	backend, err := newBackend(ctx, extents, files.close, config)
	if err != nil {
		return audio.DecodeBackend{}, errors.Join(err, files.close())
	}
	return backend, nil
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
