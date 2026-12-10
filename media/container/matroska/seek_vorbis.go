package matroska

import (
	"fmt"
	"io"
	"sort"

	"github.com/BeatGlow/audio/internal/xiph"
	"github.com/BeatGlow/audio/media"
)

// A Vorbis block time has the resolution of the timestamp scale, a millisecond
// by default, which is up to 24 frames at 48 kHz. The exact time of a packet is
// the sum of the lengths of the packets before it, so a seek reads the stream
// once, adds them up, and keeps the position of a packet about every
// vorbisIndexSpacing frames. The index is built on the first seek, not at open.
const (
	vorbisCodec        = "vorbis"
	vorbisIndexSpacing = 4096
	vorbisCheckEvery   = 256
)

// vorbisEntry is a packet with its exact time.
type vorbisEntry struct {
	at  mark
	pts int64
}

// vorbisIndex returns the exact positions of a Vorbis stream, or nil when a
// packet cannot be measured, in which case the block times are used. A
// cancelled context is an error and leaves nothing cached.
func (d *seekDemuxer) vorbisIndex(stream int) ([]vorbisEntry, error) {
	if idx, done := d.vorbis[stream]; done {
		return idx, nil
	}
	idx, err := d.buildVorbisIndex(stream)
	if err != nil {
		return nil, err
	}
	if d.vorbis == nil {
		d.vorbis = map[int][]vorbisEntry{}
	}
	d.vorbis[stream] = idx
	return idx, nil
}

func (d *seekDemuxer) buildVorbisIndex(stream int) ([]vorbisEntry, error) {
	timer, err := xiph.NewVorbisTimer(d.streams[stream].Config)
	if err != nil || d.f.firstBlock < 0 {
		return nil, nil
	}
	k := newCursor(d.shared, newInput(media.Input{Reader: io.NewSectionReader(d.at, 0, d.size), At: d.at, Size: d.size}))
	k.startAt(d.f.firstBlock)
	var (
		idx   []vorbisEntry
		total int64
		last  int64
	)
	for n := 0; ; n++ {
		if n%vorbisCheckEvery == 0 {
			if err := d.ctx.Err(); err != nil {
				return nil, err
			}
		}
		raw, err := k.nextRaw()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("matroska: %w", err)
		}
		if raw.stream != stream {
			continue
		}
		length, ok := timer.Next(raw.data)
		if !ok {
			return nil, nil
		}
		total += length
		// A packet's time is where its output ends.
		if len(idx) == 0 || total-last >= vorbisIndexSpacing {
			idx = append(idx, vorbisEntry{at: raw.at, pts: total})
			last = total
		}
	}
	return idx, nil
}

// seekVorbis lands on the last indexed packet at or before pts. It reports
// false when the stream has no exact index.
func (d *seekDemuxer) seekVorbis(stream int, pts int64) (int64, bool, error) {
	if d.streams[stream].Codec != vorbisCodec {
		return 0, false, nil
	}
	idx, err := d.vorbisIndex(stream)
	if err != nil || len(idx) == 0 {
		return 0, false, err
	}
	i := sort.Search(len(idx), func(i int) bool { return idx[i].pts > pts }) - 1
	e := idx[max(i, 0)]
	d.k.restore(e.at)
	return min(e.pts, pts), true, nil
}
