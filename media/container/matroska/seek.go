package matroska

import (
	"fmt"
	"io"
	"slices"
	"sort"

	"github.com/BeatGlow/audio/media"
)

// SeekPacket implements media.PacketSeeker. Every packet of an audio track is
// a sync point.
func (d *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if stream < 0 || stream >= len(d.streams) || d.slots[stream].skip {
		return 0, fmt.Errorf("matroska: %w: no stream %d to seek", media.ErrUnsupported, stream)
	}
	if pts < 0 {
		pts = 0
	}
	if landed, ok, err := d.seekVorbis(stream, pts); ok || err != nil {
		return landed, err
	}
	s := d.slots[stream]
	// Target in timestamp units, rounded down.
	target := s.origin + scaleFloor(pts, nanoseconds, uint64(d.f.scale)*s.tb)
	var first *seekHit
	for _, off := range d.starts(d.f.tracks, stream, target) {
		hit, err := d.scan(d.k, stream, off, pts)
		if err != nil {
			return 0, fmt.Errorf("matroska: %w", err)
		}
		if hit != nil {
			d.k.restore(hit.at)
			return hit.pts, nil
		}
	}
	// No packet at or before the target: start from the first one.
	if d.f.firstBlock >= 0 {
		var err error
		if first, err = d.scan(d.k, stream, d.f.firstBlock, -1); err != nil {
			return 0, fmt.Errorf("matroska: %w", err)
		}
	}
	if first == nil {
		return 0, fmt.Errorf("matroska: %w: stream %d has no packets", io.EOF, stream)
	}
	d.k.restore(first.at)
	return min(first.pts, pts), nil
}

type seekHit struct {
	at  mark
	pts int64
}

// scan reads the packets of a stream from the cluster at off and returns the
// last whose time is not after pts. A negative pts returns the first packet.
func (d *seekDemuxer) scan(k *cursor, stream int, off, pts int64) (*seekHit, error) {
	if id, _, _, _, err := readHeaderAt(d.at, off, d.size); err != nil || id != idCluster {
		return nil, nil
	}
	k.startAt(off)
	var best *seekHit
	for {
		raw, err := k.nextRaw()
		if err == io.EOF {
			return best, nil
		}
		if err != nil {
			return nil, err
		}
		if raw.stream != stream {
			continue
		}
		p := k.finalize(raw)
		if p.PTS == media.NoTime || !p.Sync {
			continue
		}
		if pts < 0 {
			return &seekHit{at: raw.at, pts: p.PTS}, nil
		}
		if p.PTS > pts {
			return best, nil
		}
		best = &seekHit{at: raw.at, pts: p.PTS}
	}
}

// starts lists the cluster offsets to try for a target, the best first and
// each later one earlier in the file. It uses the Cues, and the cluster index
// when the file has none.
func (d *seekDemuxer) starts(tracks []*track, stream int, target int64) []int64 {
	f := d.f
	number := d.slots[stream].number
	cues := f.cues
	own := slices.DeleteFunc(slices.Clone(cues), func(c cue) bool { return c.track != number })
	if len(own) > 0 {
		cues = own
	}
	var offs []int64
	if len(cues) > 0 {
		i := sort.Search(len(cues), func(i int) bool { return cues[i].time > target }) - 1
		for ; i >= 0; i-- {
			off := f.segBody + cues[i].pos
			if len(offs) == 0 || offs[len(offs)-1] != off {
				offs = append(offs, off)
			}
		}
	}
	cl := f.clusters
	i := sort.Search(len(cl), func(i int) bool { return cl[i].ts > target || cl[i].ts < 0 }) - 1
	for ; i >= 0; i-- {
		offs = append(offs, cl[i].off)
	}
	return offs
}

// StreamLength implements media.StreamLengther for streams whose codec has an
// exact packet length. It reads the stream once and keeps the result.
func (d *seekDemuxer) StreamLength(stream int) (int64, bool) {
	if stream < 0 || stream >= len(d.streams) {
		return 0, false
	}
	if _, done := d.known[stream]; done {
		return d.counts[stream], d.counts[stream] >= 0
	}
	n := d.count(stream)
	d.known[stream] = true
	d.counts[stream] = n
	return n, n >= 0
}

// count adds up the lengths of the packets of a stream, or returns -1.
func (d *seekDemuxer) count(stream int) int64 {
	s := d.slots[stream]
	if s.skip || s.timer == nil || !d.exact(stream) || d.f.firstBlock < 0 {
		return -1
	}
	k := newCursor(d.shared, newInput(media.Input{Reader: io.NewSectionReader(d.at, 0, d.size), At: d.at, Size: d.size}))
	k.startAt(d.f.firstBlock)
	var total int64
	for {
		raw, err := k.nextRaw()
		if err == io.EOF {
			break
		}
		if err != nil {
			return -1
		}
		if raw.stream != stream {
			continue
		}
		p := k.finalize(raw)
		if p.Duration == media.NoTime {
			return -1
		}
		total += p.Duration - p.TrimStart - p.TrimEnd
	}
	total -= d.streams[stream].PreSkip
	return max(total, 0)
}

// exact reports whether the codec of a stream has an exact packet length.
func (d *seekDemuxer) exact(stream int) bool {
	_, exact := timingFor(d.streams[stream])
	return exact
}
