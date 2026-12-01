package ogg

import (
	"context"
	"errors"
	"io"
	"sort"
)

type oggSeekPoint struct {
	offset   int64
	previous uint32 // sequence number immediately before the page
	granule  int64  // decoded samples before the page
}

// SeekIndex locates page boundaries in a selected logical stream.
type SeekIndex struct {
	source  *io.SectionReader
	serial  uint32
	initial oggSeekPoint
	points  []oggSeekPoint
	end     int64
	loaded  bool
	err     error
}

// NewSeekIndex starts an index from the current source and packet position.
func NewSeekIndex(source *io.SectionReader, packets *Reader) *SeekIndex {
	offset, _ := source.Seek(0, io.SeekCurrent)
	return &SeekIndex{
		source: source, serial: packets.serial,
		initial: oggSeekPoint{offset: offset, previous: packets.seq},
	}
}

func (s *SeekIndex) packets(point oggSeekPoint) *Reader {
	return &Reader{
		source: io.NewSectionReader(s.source, point.offset, s.source.Size()-point.offset),
		serial: s.serial,
		seq:    point.previous,
	}
}

// Load builds the seek index. It calls origin to resolve the first granule.
// The remaining scan reads only headers and lacing
// tables. An anchor never starts with a continued packet. Playback verifies CRCs.
func (s *SeekIndex) Load(ctx context.Context, origin func(*Reader) (int64, error)) error {
	if !s.loaded {
		s.loaded = true
		s.err = s.build(ctx, origin)
	}
	return s.err
}

func (s *SeekIndex) build(ctx context.Context, origin func(*Reader) (int64, error)) error {
	base, err := origin(s.packets(s.initial))
	if err != nil {
		return err
	}
	s.initial.granule, s.end = base, base
	s.points = append(s.points, s.initial)
	scan := io.NewSectionReader(s.source, 0, s.source.Size())
	pos, seq := s.initial.offset, s.initial.previous
	var page oggPage
	var continued bool
	const maxOggIndexPages = 1 << 20
	for pages := 0; pos < scan.Size(); pages++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if pages == maxOggIndexPages {
			return errors.New("too many pages in Ogg seek index")
		}
		if _, err := scan.Seek(pos, io.SeekStart); err != nil {
			return err
		}
		if _, err := page.readHeader(scan); err != nil {
			return required(err)
		}
		size := int64(oggHeaderSize + len(page.laces) + len(page.body))
		if size > scan.Size()-pos {
			return io.ErrUnexpectedEOF
		}
		start := pos
		pos += size
		if page.serial != s.serial {
			continue
		}
		if page.seq != seq+1 || page.flags&oggBOS != 0 || (page.flags&oggContinued != 0) != continued {
			return errors.New("invalid Ogg page sequence or packet continuation")
		}
		if !continued && s.end > s.points[len(s.points)-1].granule {
			s.points = append(s.points, oggSeekPoint{offset: start, previous: seq, granule: s.end})
		}
		seq = page.seq
		if len(page.laces) != 0 {
			continued = page.laces[len(page.laces)-1] == 255
		}
		if page.lastEnd >= 0 {
			if page.granule < s.end {
				return errors.New("invalid Ogg page granule in seek index")
			}
			s.end = page.granule
		}
		if page.flags&oggEOS != 0 {
			break
		}
	}
	if continued {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// StartGranule returns the decoded sample position at the first audio page.
func (s *SeekIndex) StartGranule() int64 { return s.initial.granule }

// EndGranule returns the decoded sample position at the last indexed page.
func (s *SeekIndex) EndGranule() int64 { return s.end }

// ReaderAt starts a packet reader at the last indexed page at or before granule.
func (s *SeekIndex) ReaderAt(granule int64) (*Reader, int64) {
	if len(s.points) == 0 {
		return s.packets(s.initial), s.initial.granule
	}
	point := s.before(granule)
	return s.packets(point), point.granule
}

func (s *SeekIndex) before(granule int64) oggSeekPoint {
	i := sort.Search(len(s.points), func(i int) bool { return s.points[i].granule > granule })
	return s.points[max(0, i-1)]
}
