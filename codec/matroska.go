package codec

import (
	"context"
	"io"
	"os"
)

const (
	maxMatroskaRead       = 16 << 20
	maxMatroskaPacket     = 1 << 20
	minMatroskaReadWindow = 256
	maxMatroskaReadWindow = 16 << 10
)

// Local regular files can serve adjacent EBML headers and audio payloads
// from one read. Keep custom ReaderAt sources on their exact-read path.
func matroskaFileReadWindow(ctx context.Context, input *io.SectionReader, source io.ReaderAt) *io.SectionReader {
	for {
		section, ok := source.(*io.SectionReader)
		if !ok {
			break
		}
		source, _, _ = section.Outer()
	}
	file, ok := source.(*os.File)
	if !ok {
		return input
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return input
	}
	window := &matroskaReadWindow{source: input}
	return io.NewSectionReader(contextReaderAt{
		ctx,
		window,
	}, 0, input.Size())
}

type matroskaReadWindow struct {
	source io.ReaderAt
	data   [maxMatroskaReadWindow]byte
	start  int64
	size   int
}

func (r *matroskaReadWindow) ReadAt(dst []byte, offset int64) (int, error) {
	if len(dst) == 0 || len(dst) > len(r.data) || offset < 0 {
		return r.source.ReadAt(dst, offset)
	}
	if offset >= r.start && offset-r.start <= int64(r.size-len(dst)) {
		return copy(dst, r.data[offset-r.start:r.size]), nil
	}
	// A packet payload may be behind the sequential EBML scan. Keep the
	// scan's read window when that payload is outside it.
	if r.size != 0 && offset < r.start {
		return r.source.ReadAt(dst, offset)
	}
	// Grow for nearby reads and restart small after skipping an interleaved
	// video block. Sparse files should only fetch a little around each seek.
	span := minMatroskaReadWindow
	if offset-r.start <= int64(r.size+minMatroskaReadWindow) {
		span = max(span, 2*r.size)
	}
	span = min(len(r.data), max(span, len(dst)))
	r.start = offset
	r.size, _ = r.source.ReadAt(r.data[:span], offset)
	if r.size < len(dst) {
		// Retry the exact span so a short prefetch cannot mask an input error.
		return r.source.ReadAt(dst, offset)
	}
	return copy(dst, r.data[:r.size]), nil
}
