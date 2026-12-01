package wire

import (
	"errors"
	"io"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
)

const maxPictureHead = 64 << 10

type id3TagReader struct {
	source *io.SectionReader
	unsync *id3UnsyncReader
	offset int64
}

func (r *id3TagReader) readAt(dst []byte, at int64) (int, error) {
	if r.unsync == nil {
		return r.source.ReadAt(dst, at)
	}
	if at < r.offset {
		return 0, io.ErrUnexpectedEOF
	}
	if at > r.offset {
		n, err := io.CopyN(io.Discard, r.unsync, at-r.offset)
		r.offset += n
		if err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(r.unsync, dst)
	r.offset += int64(n)
	return n, err
}

func (r *id3TagReader) readPicture(at, size int64, name id3FrameID, frameUnsync bool, decodedSize int64) (tagdata.Artwork, error) {
	raw := io.NewSectionReader(r.source, at, size)
	var input io.Reader = raw
	switch {
	case r.unsync != nil:
		if _, err := r.readAt(nil, at); err != nil {
			return tagdata.Artwork{}, err
		}
		raw, input, decodedSize = r.source, r.unsync, size
	case frameUnsync:
		input = &id3UnsyncReader{
			source:    raw,
			remaining: -1,
		}
	default:
		decodedSize = size
	}
	budget := min(size, maxPictureHead)
	header := &io.LimitedReader{
		R: input,
		N: budget,
	}
	mime, role, description, err := readID3PictureHeader(header, name)
	prefixSize := budget - header.N
	if r.unsync != nil {
		r.offset += prefixSize
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return tagdata.Artwork{}, nil
	}
	if err != nil || mime == "" {
		return tagdata.Artwork{}, err
	}
	pos, err := raw.Seek(0, io.SeekCurrent)
	if err != nil {
		return tagdata.Artwork{}, err
	}
	stored := raw.Size() - pos
	if stored == 0 {
		return tagdata.Artwork{}, nil
	}
	if decodedSize >= 0 {
		decodedSize -= prefixSize
		if decodedSize <= 0 || decodedSize > stored {
			return tagdata.Artwork{}, nil
		}
	}
	if r.unsync != nil {
		at = 0
	}
	if r.unsync == nil && !frameUnsync {
		return tagdata.NewArtwork(r.source, at+pos, stored, mime, role, description), nil
	}
	return tagdata.NewTransformedArtwork(
		r.source,
		at+pos,
		stored,
		decodedSize,
		mime,
		role,
		description,
		func(src io.Reader) io.Reader {
			return &id3UnsyncReader{
				source:    src,
				remaining: decodedSize,
			}
		},
	), nil
}

func readID3PictureHeader(r io.Reader, name id3FrameID) (string, tagdata.ArtworkRole, string, error) {
	var scratch [3]byte
	if _, err := io.ReadFull(r, scratch[:1]); err != nil {
		return "", 0, "", err
	}
	encoding := scratch[0]
	if encoding > 3 {
		return "", 0, "", nil
	}
	var mime string
	if name == id3V22Picture {
		if _, err := io.ReadFull(r, scratch[:]); err != nil {
			return "", 0, "", err
		}
		switch string(scratch[:]) {
		case id3PictureJPG:
			mime = mimeJPEG
		case id3PicturePNG:
			mime = mimePNG
		}
	} else {
		field, err := readID3PictureString(r, scratch[:1])
		if err != nil {
			return "", 0, "", err
		}
		mime = string(field)
	}
	if !strings.HasPrefix(mime, "image/") {
		return "", 0, "", nil
	}
	if _, err := io.ReadFull(r, scratch[:1]); err != nil {
		return "", 0, "", err
	}
	role := tagdata.Other
	switch scratch[0] {
	case 3:
		role = tagdata.FrontCover
	case 4:
		role = tagdata.BackCover
	}
	width := 1
	if encoding == 1 || encoding == 2 {
		width = 2
	}
	description, err := readID3PictureString(r, scratch[:width])
	return mime, role, id3Text(description, encoding), err
}

// Read one code unit at a time to stop before the first image byte.
func readID3PictureString(r io.Reader, unit []byte) ([]byte, error) {
	var text []byte
	for {
		if _, err := io.ReadFull(r, unit); err != nil {
			return nil, err
		}
		if unit[0] == 0 && (len(unit) == 1 || unit[1] == 0) {
			return text, nil
		}
		text = append(text, unit...)
	}
}

type id3UnsyncReader struct {
	source    io.Reader
	remaining int64
	afterFF   bool
}

func (r *id3UnsyncReader) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if r.remaining > 0 {
		dst = dst[:min(int64(len(dst)), r.remaining)]
	}
	for {
		n, err := r.source.Read(dst)
		out, afterFF := unstuffID3(dst[:n], r.afterFF)
		r.afterFF = afterFF
		if r.remaining > 0 {
			r.remaining -= int64(out)
			if errors.Is(err, io.EOF) && r.remaining > 0 {
				err = io.ErrUnexpectedEOF
			}
		}
		if out != 0 || err != nil {
			return out, err
		}
	}
}
