package flac

import (
	"fmt"
	"io"
	"sort"
)

// maxIndex bounds the frame index. Beyond it the index keeps every second
// entry, so a seek decodes a few frames more.
const maxIndex = 1 << 16

// seekDemuxer adds seeking and exact frame counts to the demuxer. It needs
// random access.
type seekDemuxer struct {
	*demuxer
	at         io.ReaderAt
	size       int64
	firstFrame int64       // Input offset of the first frame.
	table      []seekPoint // The SEEKTABLE points in use, or nil once one proved wrong.
	index      *frameIndex
}

// frameIndex lists frame starts, for files without a usable SEEKTABLE.
type frameIndex struct {
	points   []seekPoint
	total    int64 // Samples, when the scan reached the end of the file.
	complete bool
}

// reader returns a read function over the input from offset.
func (d *seekDemuxer) reader(offset int64) func([]byte) (int, error) {
	at, size := d.at, d.size
	return func(p []byte) (int, error) {
		if offset >= size {
			return 0, io.EOF
		}
		if rest := size - offset; int64(len(p)) > rest {
			p = p[:rest]
		}
		n, err := at.ReadAt(p, offset)
		offset += int64(n)
		return n, err
	}
}

// StreamLength implements media.StreamLengther. STREAMINFO gives the count when
// it has one. Otherwise the first call scans the file.
func (d *seekDemuxer) StreamLength(stream int) (int64, bool) {
	if stream != 0 {
		return 0, false
	}
	if d.info.TotalSamples != 0 {
		return int64(d.info.TotalSamples), true
	}
	if d.buildIndex() != nil || !d.index.complete {
		return 0, false
	}
	return d.index.total, true
}

// SeekPacket implements media.PacketSeeker. It lands on the start of a frame
// at or before pts, from the SEEKTABLE when its point agrees with the frame
// header there, and from the frame index otherwise.
func (d *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if stream != 0 {
		return 0, fmt.Errorf("flac: no stream %d", stream)
	}
	pts = max(pts, 0)
	if total := int64(d.info.TotalSamples); total != 0 && pts >= total {
		d.sp.reset(d.reader(d.size), d.size, total)
		return total, nil
	}
	p, err := d.locate(pts)
	if err != nil {
		return 0, err
	}
	d.sp.reset(d.reader(d.firstFrame+p.offset), d.firstFrame+p.offset, p.sample)
	return p.sample, nil
}

// locate finds the frame start at or before pts.
func (d *seekDemuxer) locate(pts int64) (seekPoint, error) {
	if d.table != nil {
		if p, ok := floor(d.table, pts); !ok {
			return seekPoint{}, nil // Before the first point: the first frame.
		} else if d.agrees(p) {
			return p, nil
		}
		d.table = nil
	}
	if err := d.buildIndex(); err != nil {
		return seekPoint{}, err
	}
	p, _ := floor(d.index.points, pts)
	return p, nil
}

// floor returns the last point with a sample at or before pts.
func floor(points []seekPoint, pts int64) (seekPoint, bool) {
	i := sort.Search(len(points), func(i int) bool { return points[i].sample > pts })
	if i == 0 {
		return seekPoint{}, false
	}
	return points[i-1], true
}

// agrees checks a SEEKTABLE point against the frame header it names: a frame
// must start there, and it must start at the sample the point claims.
func (d *seekDemuxer) agrees(p seekPoint) bool {
	if p.offset >= d.size-d.firstFrame {
		return false
	}
	var raw [maxFrameHeader]byte
	n, err := d.at.ReadAt(raw[:min(int64(len(raw)), d.size-d.firstFrame-p.offset)], d.firstFrame+p.offset)
	if n == 0 || err != nil && err != io.EOF {
		return false
	}
	fi, err := d.sp.hp.Parse(raw[:n], d.info.StreamInfo)
	if err != nil {
		return false
	}
	switch {
	case fi.Variable:
		return int64(fi.Number) == p.sample
	case d.info.MinBlockSize == d.info.MaxBlockSize && d.info.MaxBlockSize != 0:
		return int64(fi.Number)*int64(d.info.MaxBlockSize) == p.sample
	}
	return false
}

// buildIndex scans every frame once. A damaged file gives a partial index,
// which is complete only when the scan reached the end of the file.
func (d *seekDemuxer) buildIndex() error {
	if d.index != nil {
		return nil
	}
	sp := newSplitter(d.reader(d.firstFrame), d.info)
	sp.offset = d.firstFrame
	idx := &frameIndex{}
	stride := 1
	for k := 0; ; k++ {
		if k%256 == 0 {
			if err := d.ctx.Err(); err != nil {
				return err
			}
		}
		f, err := sp.next()
		if err == io.EOF {
			idx.complete = true
			break
		}
		if err != nil {
			break
		}
		if k%stride == 0 {
			idx.points = append(idx.points, seekPoint{f.pts, f.offset - d.firstFrame})
			if len(idx.points) >= maxIndex {
				for i := 0; 2*i < len(idx.points); i++ {
					idx.points[i] = idx.points[2*i]
				}
				idx.points = idx.points[:(len(idx.points)+1)/2]
				stride *= 2
			}
		}
	}
	idx.total = sp.pts
	if len(idx.points) == 0 {
		idx.points = []seekPoint{{}}
	}
	d.index = idx
	return nil
}
