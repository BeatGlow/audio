package mp4

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

const (
	MaxMovieSize     = 16 << 20
	MaxPacketSize    = 4 << 20
	MaxPackets       = 1 << 20
	maxTopLevelBoxes = 65536
)

var ErrNoALACTrack = errors.New("mp4: no ALAC track found")

// ErrSampleLimit indicates that a track exceeds the packet index budget.
var ErrSampleLimit = errors.New("mp4: sample count exceeds limit")

var errLayout = errors.New("mp4: invalid audio sample table")

// SampleInfo identifies one packet in the source file.
type SampleInfo struct {
	Offset uint64
	Size   uint32
}

// Sniff reports whether the prefix starts with a recognized top-level MP4 box.
func Sniff(prefix []byte) bool {
	if len(prefix) >= 8 {
		switch string(prefix[4:8]) {
		case boxFileType, boxMovie, boxMediaData, boxFree, boxSkip, boxWide, boxProgressiveInfo, boxUserType:
			return true
		}
	}
	return false
}

type extent struct{ start, end int64 }

type boxHeader struct {
	kind       [4]byte
	size       int64
	headerSize int64
}

// parseHeader checks a box against the remaining size of its parent.
func parseHeader(data []byte, remaining int64) (boxHeader, error) {
	if len(data) < 8 {
		return boxHeader{}, io.ErrUnexpectedEOF
	}
	h := boxHeader{kind: [4]byte(data[4:8]), headerSize: 8}
	size := uint64(binary.BigEndian.Uint32(data))
	switch size {
	case 0:
		size = uint64(remaining)
	case 1:
		if len(data) < 16 {
			return boxHeader{}, io.ErrUnexpectedEOF
		}
		size, h.headerSize = binary.BigEndian.Uint64(data[8:]), 16
	}
	if size < uint64(h.headerSize) || size > uint64(remaining) {
		return boxHeader{}, fmt.Errorf("mp4: box %q size %d exceeds its bounds", string(h.kind[:]), size)
	}
	h.size = int64(size)
	return h, nil
}

func fileHeader(r io.ReadSeeker, at, end int64, data *[16]byte) (boxHeader, error) {
	if end-at < 8 {
		return boxHeader{}, io.ErrUnexpectedEOF
	}
	if _, err := r.Seek(at, io.SeekStart); err != nil {
		return boxHeader{}, err
	}
	n := 8
	if _, err := io.ReadFull(r, data[:n]); err != nil {
		return boxHeader{}, err
	}
	if binary.BigEndian.Uint32(data[:]) == 1 {
		n = 16
		if end-at < int64(n) {
			return boxHeader{}, io.ErrUnexpectedEOF
		}
		if _, err := io.ReadFull(r, data[8:n]); err != nil {
			return boxHeader{}, err
		}
	}
	return parseHeader(data[:n], end-at)
}

func walkBoxes(data []byte, visit func(kind [4]byte, body []byte) error) error {
	for len(data) != 0 {
		h, err := parseHeader(data, int64(len(data)))
		if err != nil {
			return err
		}
		if err := visit(h.kind, data[h.headerSize:h.size]); err != nil {
			return err
		}
		data = data[h.size:]
	}
	return nil
}

// FindALACTrack returns the cookie and sample locations of the first ALAC track.
func FindALACTrack(ctx context.Context, r io.ReadSeeker) ([]byte, []SampleInfo, error) {
	movie, media, err := locateMovie(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	var resultCookie []byte
	var resultSamples []SampleInfo
	err = walkBoxes(movie, func(kind [4]byte, track []byte) error {
		if string(kind[:]) != boxTrack || resultCookie != nil {
			return nil
		}
		table, err := sampleTable(track)
		if err != nil || table == nil {
			return err
		}
		resultCookie, resultSamples, err = table.read(ctx, media)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if resultCookie == nil {
		return nil, nil, ErrNoALACTrack
	}
	return resultCookie, resultSamples, nil
}

func locateMovie(ctx context.Context, r io.ReadSeeker) ([]byte, []extent, error) {
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, nil, err
	}
	var movie extent
	var media []extent
	// Reuse the header buffer across the seeks in the top-level scan.
	var header [16]byte
	for at, count := int64(0), 0; at < end; count++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if count == maxTopLevelBoxes {
			return nil, nil, fmt.Errorf("mp4: too many top-level boxes")
		}
		h, err := fileHeader(r, at, end, &header)
		if err != nil {
			return nil, nil, err
		}
		body := extent{start: at + h.headerSize, end: at + h.size}
		switch string(h.kind[:]) {
		case boxMovie:
			if movie.end != 0 {
				return nil, nil, fmt.Errorf("mp4: multiple movie boxes")
			}
			if body.end-body.start > MaxMovieSize {
				return nil, nil, fmt.Errorf("mp4: movie box exceeds %d bytes", MaxMovieSize)
			}
			movie = body
		case boxMediaData:
			media = append(media, body)
		}
		at = body.end
	}
	if movie.end == 0 {
		return nil, nil, ErrNoALACTrack
	}
	if _, err := r.Seek(movie.start, io.SeekStart); err != nil {
		return nil, nil, err
	}
	body := make([]byte, movie.end-movie.start)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, nil, err
	}
	return body, media, nil
}

func child(data []byte, name string) ([]byte, error) {
	var found []byte
	err := walkBoxes(data, func(kind [4]byte, body []byte) error {
		if string(kind[:]) == name && found == nil {
			found = body
		}
		return nil
	})
	return found, err
}

type tables struct {
	descriptions, sizes, chunks, runs, timing []byte
	wideOffsets, duplicateTiming              bool
}

func sampleTable(track []byte) (*tables, error) {
	data := track
	for _, name := range []string{boxMedia, boxMediaInfo, boxSampleTable} {
		var err error
		data, err = child(data, name)
		if err != nil || data == nil {
			return nil, err
		}
	}
	var table tables
	err := walkBoxes(data, func(kind [4]byte, body []byte) error {
		var field *[]byte
		switch string(kind[:]) {
		case boxSampleDescription:
			field = &table.descriptions
		case boxSampleSize:
			field = &table.sizes
		case boxSampleToChunk:
			field = &table.runs
		case boxSampleTiming:
			// ALAC indexes packets without consulting timing.
			table.duplicateTiming = table.timing != nil
			table.timing = body
			return nil
		case boxChunkOffset, boxChunkOffset64:
			field = &table.chunks
			table.wideOffsets = string(kind[:]) == boxChunkOffset64
		default:
			return nil
		}
		if *field != nil {
			return fmt.Errorf("%w: duplicate %s", errLayout, string(kind[:]))
		}
		*field = body
		return nil
	})
	return &table, err
}

func (t *tables) alacDescription() ([]byte, uint32, error) {
	entry, index, err := t.sampleEntry(boxALAC)
	if err != nil || entry == nil {
		return nil, 0, err
	}
	if len(entry) < 28 {
		return nil, 0, errLayout
	}
	offset := 28
	switch binary.BigEndian.Uint16(entry[8:]) {
	case 1:
		offset += 16
	case 2:
		offset += 36
	}
	if offset >= len(entry) {
		return nil, 0, errLayout
	}
	return entry[offset:], index, nil
}

func (t *tables) sampleEntry(name string) ([]byte, uint32, error) {
	if len(t.descriptions) < 8 {
		return nil, 0, nil
	}
	count, data := binary.BigEndian.Uint32(t.descriptions[4:]), t.descriptions[8:]
	for i := range count {
		h, err := parseHeader(data, int64(len(data)))
		if err != nil {
			return nil, 0, err
		}
		if string(h.kind[:]) == name {
			return data[h.headerSize:h.size], i + 1, nil
		}
		data = data[h.size:]
	}
	return nil, 0, nil
}

func tableRows(body []byte, rowSize int) ([]byte, error) {
	if len(body) < 8 {
		return nil, errLayout
	}
	count := binary.BigEndian.Uint32(body[4:])
	if count > MaxPackets || int(count) > (len(body)-8)/rowSize {
		return nil, errLayout
	}
	return body[8 : 8+int(count)*rowSize], nil
}

func (t *tables) read(ctx context.Context, media []extent) ([]byte, []SampleInfo, error) {
	cookie, description, err := t.alacDescription()
	if err != nil || cookie == nil {
		return nil, nil, err
	}
	samples, err := t.index(ctx, description, media)
	if err != nil {
		return nil, nil, err
	}
	return cookie, samples, nil
}

func (t *tables) index(ctx context.Context, description uint32, media []extent) ([]SampleInfo, error) {
	if len(t.sizes) < 12 {
		return nil, errLayout
	}
	uniform := binary.BigEndian.Uint32(t.sizes[4:])
	count := binary.BigEndian.Uint32(t.sizes[8:])
	if count > MaxPackets {
		return nil, fmt.Errorf("%w: %w", errLayout, ErrSampleLimit)
	}
	if uniform > MaxPacketSize || (uniform == 0 && int(count) > (len(t.sizes)-12)/4) {
		return nil, errLayout
	}

	geometry, err := t.geometry(description)
	if err != nil {
		return nil, err
	}
	return geometry.index(ctx, t.sizes[12:], count, uniform, media)
}

type chunkGeometry struct {
	offsets, runs []byte
	offsetWidth   int
}

func (t *tables) geometry(description uint32) (chunkGeometry, error) {
	g := chunkGeometry{offsetWidth: 4}
	if t.wideOffsets {
		g.offsetWidth = 8
	}
	var err error
	g.offsets, err = tableRows(t.chunks, g.offsetWidth)
	if err != nil {
		return chunkGeometry{}, err
	}
	g.runs, err = tableRows(t.runs, 12)
	if err != nil {
		return chunkGeometry{}, err
	}
	chunks := uint32(len(g.offsets) / g.offsetWidth)
	var last uint32
	for run := g.runs; len(run) != 0; run = run[12:] {
		first := binary.BigEndian.Uint32(run)
		count := binary.BigEndian.Uint32(run[4:])
		index := binary.BigEndian.Uint32(run[8:])
		if first <= last || (last == 0 && first != 1) || first > chunks || count == 0 || index != description {
			return chunkGeometry{}, errLayout
		}
		last = first
	}
	if chunks != 0 && last == 0 {
		return chunkGeometry{}, errLayout
	}
	return g, nil
}

func (g chunkGeometry) index(ctx context.Context, sizes []byte, total, uniform uint32, media []extent) ([]SampleInfo, error) {
	// Bound allocation even for a constant-size sample table.
	var mediaBytes uint64
	for _, m := range media {
		mediaBytes += uint64(m.end - m.start)
	}
	if uint64(total)*uint64(max(1, uniform)) > mediaBytes {
		return nil, errLayout
	}
	samples := make([]SampleInfo, total)
	var next, perChunk uint32
	for chunk, offsets := uint32(1), g.offsets; len(offsets) != 0; chunk++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(g.runs) != 0 && binary.BigEndian.Uint32(g.runs) == chunk {
			perChunk = binary.BigEndian.Uint32(g.runs[4:])
			g.runs = g.runs[12:]
		}
		at := uint64(binary.BigEndian.Uint32(offsets))
		if g.offsetWidth == 8 {
			at = binary.BigEndian.Uint64(offsets)
		}
		offsets = offsets[g.offsetWidth:]
		body, ok := containingMedia(media, at)
		if !ok || perChunk > total-next {
			return nil, errLayout
		}

		// Validate the chunk slice once and fill its entries directly.
		end := uint64(body.end)
		chunkSamples := samples[next : next+perChunk]
		for i := range chunkSamples {
			size := uniform
			if size == 0 {
				size = binary.BigEndian.Uint32(sizes)
				sizes = sizes[4:]
			}
			if size == 0 || size > MaxPacketSize || uint64(size) > end-at {
				return nil, errLayout
			}
			chunkSamples[i] = SampleInfo{Offset: at, Size: size}
			at += uint64(size)
		}
		next += perChunk
	}
	if next != total {
		return nil, errLayout
	}
	return samples, nil
}

// Most audio files have a single media payload. Reserve binary search for
// files that actually split their data across boxes.
func containingMedia(media []extent, at uint64) (extent, bool) {
	if len(media) == 1 {
		body := media[0]
		return body, at >= uint64(body.start) && at < uint64(body.end)
	}
	i := sort.Search(len(media), func(i int) bool { return uint64(media[i].end) > at })
	if i == len(media) || at < uint64(media[i].start) {
		return extent{}, false
	}
	return media[i], true
}
