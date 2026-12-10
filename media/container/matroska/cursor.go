package matroska

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio/media"
)

// slot is one stream of the demuxer and how its blocks turn into packets.
type slot struct {
	number uint64 // TrackNumber, matched against block headers.
	skip   bool   // Blocks of the track are not delivered.
	num    uint64 // Nanoseconds per timestamp unit times ticks per second.
	tb     uint64 // Ticks per second.
	timer  func([]byte) (int64, bool)
	sync   func([]byte) bool
	defNS  int64 // DefaultDuration of one frame in nanoseconds, or zero.
	origin int64 // Time of the first frame of the track, in timestamp units.
	grid   int64 // Length in ticks of the first packet, or zero. Block times snap to its multiples.
	tol    int64 // One timestamp unit in ticks.
}

const nanoseconds = 1_000_000_000

// shared is what every cursor over one file has in common.
type shared struct {
	ctx   context.Context
	f     *file
	slots []*slot
}

// lookup returns the slot of a track number, or -1.
func (s *shared) lookup(number uint64) int {
	for i, sl := range s.slots {
		if sl.number == number && !sl.skip {
			return i
		}
	}
	return -1
}

// cluster is the cluster a cursor is inside.
type cluster struct {
	active  bool
	unknown bool
	ts      int64
	end     int64 // Offset after the cluster; meaningless when unknown.
}

// mark is the position of a frame: the block's element, the cluster around it
// and the index of the frame in the block.
type mark struct {
	elem  int64
	cl    cluster
	frame int
}

// rawPacket is a frame before its times are converted.
type rawPacket struct {
	stream   int
	data     []byte
	ts       int64 // Block time in timestamp units.
	frame    int
	frames   int
	padNS    int64
	blockDur int64 // BlockDuration in timestamp units, or -1.
	off      int64
	at       mark
}

// blockState is the block being delivered.
type blockState struct {
	stream   int
	ts       int64
	elem     int64
	cl       cluster
	count    int
	next     int
	off      [257]int
	base     int64
	padNS    int64
	blockDur int64
}

// cursor walks the clusters of one file and yields the frames of every
// delivered track in file order.
type cursor struct {
	*shared
	c       *input
	cl      cluster
	blk     blockState
	buf     []byte
	resume  int
	acc     int64
	accOK   bool
	pending []rawPacket // Frames read ahead of the consumer, owning their data.
	err     error
}

func newCursor(s *shared, c *input) *cursor { return &cursor{shared: s, c: c} }

// startAt repositions a random-access cursor at the start of a top-level
// element.
func (k *cursor) startAt(off int64) {
	k.c.seek(off)
	k.cl = cluster{}
	k.blk.count, k.blk.next = 0, 0
	k.resume = 0
	k.pending = nil
	k.err = nil
}

// restore repositions at a frame.
func (k *cursor) restore(m mark) {
	k.c.seek(m.elem)
	k.cl = m.cl
	k.blk.count, k.blk.next = 0, 0
	k.resume = m.frame
	k.pending = nil
	k.err = nil
}

// isSegmentChild reports whether id can only follow a cluster at segment
// level. It ends a cluster of unknown size.
func isSegmentChild(id uint64) bool {
	switch id {
	case idCluster, idInfo, idTracks, idSeekHead, idCues, idTags, idAttachments, idChapters:
		return true
	}
	return false
}

// nextRaw returns the next frame of a delivered track. Its data is borrowed
// until the next call.
func (k *cursor) nextRaw() (rawPacket, error) {
	if k.err != nil {
		return rawPacket{}, k.err
	}
	for k.blk.next >= k.blk.count {
		if err := k.readBlock(); err != nil {
			if err != io.EOF {
				k.err = err
			}
			return rawPacket{}, err
		}
	}
	b := &k.blk
	i := b.next
	b.next++
	return rawPacket{
		stream:   b.stream,
		data:     k.buf[b.off[i]:b.off[i+1]],
		ts:       b.ts,
		frame:    i,
		frames:   b.count,
		padNS:    b.padNS,
		blockDur: b.blockDur,
		off:      b.base + int64(b.off[i]),
		at:       mark{elem: b.elem, cl: b.cl, frame: i},
	}, nil
}

// readBlock reads elements until a block of a delivered track is in blk.
func (k *cursor) readBlock() error {
	c := k.c
	for budget := maxScan; ; budget-- {
		if budget < 0 {
			return fmt.Errorf("matroska: %w: no packet within %d elements", errLimit, maxScan)
		}
		if budget&0xff == 0 {
			if err := k.ctx.Err(); err != nil {
				return err
			}
		}
		if k.cl.active && !k.cl.unknown && c.pos >= k.cl.end {
			k.cl.active = false
		}
		hdr, err := c.peek(16)
		if err != nil {
			return err
		}
		id, size, unknown, n, err := elementHeader(hdr)
		if err != nil {
			if errors.Is(err, errTruncated) && len(hdr) < 16 {
				return io.EOF // A header cut off by the end of the file.
			}
			return fmt.Errorf("matroska: %w at offset %d", err, c.pos)
		}
		if !k.cl.active {
			switch id {
			case idCluster:
				start := c.pos
				if err := c.discard(int64(n)); err != nil {
					return err
				}
				k.cl = cluster{active: true, unknown: unknown, end: math.MaxInt64}
				if !unknown {
					k.cl.end = start + int64(n) + size
				}
			case idEBML, idSegment:
				return io.EOF // The next file of a concatenation.
			default:
				if unknown {
					return fmt.Errorf("matroska: element %#x of unknown size at offset %d", id, c.pos)
				}
				if err := c.skip(int64(n) + size); err != nil {
					return err
				}
			}
			continue
		}
		if k.cl.unknown && (isSegmentChild(id) || id == idEBML || id == idSegment) {
			k.cl.active = false
			continue
		}
		if unknown {
			return fmt.Errorf("matroska: element %#x of unknown size inside a cluster", id)
		}
		if !k.cl.unknown && c.pos+int64(n)+size > k.cl.end {
			return fmt.Errorf("matroska: element %#x overruns its cluster: %w", id, io.ErrUnexpectedEOF)
		}
		switch id {
		case idTimestamp:
			if err := c.discard(int64(n)); err != nil {
				return err
			}
			if size > 8 {
				return errBadHeader
			}
			var raw [8]byte
			if err := c.readFull(raw[:size]); err != nil {
				return err
			}
			v, _ := uintValue(raw[:size])
			k.cl.ts = int64(min(v, math.MaxInt64))
		case idSimpleBlock:
			elem := c.pos
			if err := c.discard(int64(n)); err != nil {
				return err
			}
			if _, err := k.parseBlock(elem, size, 0, -1); err != nil {
				return err
			}
		case idBlockGroup:
			if err := k.readGroup(n, size); err != nil {
				return err
			}
		default:
			if err := c.skip(int64(n) + size); err != nil {
				return err
			}
		}
		if k.blk.next < k.blk.count {
			if k.resume > 0 {
				k.blk.next = min(k.resume, k.blk.count)
				k.resume = 0
			}
			if k.blk.next < k.blk.count {
				return nil
			}
		}
	}
}

// readGroup reads a BlockGroup whose header, n bytes, is next in the input.
func (k *cursor) readGroup(n int, size int64) error {
	c := k.c
	elem := c.pos
	end := elem + int64(n) + size
	if err := c.discard(int64(n)); err != nil {
		return err
	}
	var pad int64
	dur := int64(-1)
	got := false
	for c.pos < end {
		hdr, err := c.peek(16)
		if err != nil {
			return headError(err)
		}
		id, esize, unknown, hn, err := elementHeader(hdr)
		if err != nil {
			return fmt.Errorf("matroska: %w at offset %d", err, c.pos)
		}
		if unknown || c.pos+int64(hn)+esize > end {
			return fmt.Errorf("matroska: block group element %#x overruns: %w", id, io.ErrUnexpectedEOF)
		}
		switch id {
		case idBlock:
			start := c.pos
			if err := c.discard(int64(hn)); err != nil {
				return err
			}
			ok, err := k.parseBlock(elem, esize, start, 0)
			if err != nil {
				return err
			}
			if !ok {
				return c.skip(end - c.pos)
			}
			got = true
		case idDiscardPadding, idBlockDuration:
			if err := c.discard(int64(hn)); err != nil {
				return err
			}
			if esize > 8 {
				return errBadHeader
			}
			var raw [8]byte
			if err := c.readFull(raw[:esize]); err != nil {
				return err
			}
			if id == idDiscardPadding {
				pad, _ = intValue(raw[:esize])
			} else {
				v, _ := uintValue(raw[:esize])
				dur = int64(min(v, math.MaxInt64))
			}
		default:
			if err := c.skip(int64(hn) + esize); err != nil {
				return err
			}
		}
	}
	if got {
		k.blk.padNS, k.blk.blockDur = pad, dur
	}
	return nil
}

// parseBlock reads the body of a block, size bytes at the current position,
// and splits it into frames. It skips the body and reports false when the
// track is not delivered. elem is the offset of the SimpleBlock or BlockGroup
// element.
func (k *cursor) parseBlock(elem, size, _ int64, _ int) (bool, error) {
	c := k.c
	prefix, err := c.peek(int(min(size, 16)))
	if err != nil {
		return false, headError(err)
	}
	number, w := readVint(prefix)
	if w == 0 || size < int64(w)+3 {
		return false, fmt.Errorf("matroska: invalid block header at offset %d", c.pos)
	}
	if number == 0 {
		return false, errors.New("matroska: block of track zero")
	}
	stream := k.lookup(number)
	if stream < 0 {
		return false, c.skip(size)
	}
	if size > maxBlock {
		return false, fmt.Errorf("matroska: %w: block of %d bytes", errLimit, size)
	}
	k.buf = slices.Grow(k.buf[:0], int(size))[:size]
	base := c.pos
	if err := c.readFull(k.buf); err != nil {
		return false, err
	}
	b := &k.blk
	b.stream, b.elem, b.cl, b.base = stream, elem, k.cl, base
	rel := int64(int16(uint16(k.buf[w])<<8 | uint16(k.buf[w+1])))
	b.ts = k.cl.ts + rel
	b.padNS, b.blockDur = 0, -1
	flags := k.buf[w+2]
	if err := b.lace(k.buf, w+3, flags&6); err != nil {
		return false, err
	}
	return true, nil
}

// lace fills the frame offsets of a block body whose payload starts at p.
func (b *blockState) lace(body []byte, p int, mode byte) error {
	b.next = 0
	if mode == 0 {
		b.count, b.off[0], b.off[1] = 1, p, len(body)
		if p == len(body) {
			return errZeroFrame
		}
		return nil
	}
	if p >= len(body) {
		return errTruncated
	}
	count := int(body[p]) + 1
	pos := p + 1
	if mode == 4 { // Fixed-size lacing.
		total := len(body) - pos
		if total%count != 0 || total == 0 {
			return errors.New("matroska: fixed lace has unequal frame sizes")
		}
		size := total / count
		for i := 0; i <= count; i++ {
			b.off[i] = pos + i*size
		}
		b.count = count
		return nil
	}
	b.off[0] = pos
	sum := 0
	var previous int64
	for i := 0; i < count-1; i++ {
		var size int64
		switch mode {
		case 2: // Xiph lacing.
			for {
				if pos >= len(body) {
					return errTruncated
				}
				v := body[pos]
				pos++
				size += int64(v)
				if v != 255 {
					break
				}
				if size > maxBlock {
					return errLimit
				}
			}
		default: // EBML lacing.
			v, w := readVint(body[min(pos, len(body)):])
			if w == 0 {
				return errTruncated
			}
			pos += w
			size = int64(v)
			if i != 0 {
				size = previous + size - (int64(1)<<(7*w-1) - 1)
			}
		}
		if size <= 0 || size > maxBlock {
			return errZeroFrame
		}
		previous = size
		sum += int(size)
		if pos+sum > len(body) {
			return errTruncated
		}
		b.off[i+1] = sum // Relative for now, made absolute below.
	}
	last := len(body) - pos - sum
	if last <= 0 {
		return errZeroFrame
	}
	for i := 0; i < count-1; i++ {
		b.off[i+1] += pos
	}
	b.off[0] = pos
	b.off[count] = len(body)
	b.count = count
	return nil
}

var errZeroFrame = fmt.Errorf("matroska: block frame of no bytes: %w", io.ErrUnexpectedEOF)

// finalize turns a frame into a packet in ticks of its stream's TimeBase. It
// must see the frames of a block in order.
func (k *cursor) finalize(r rawPacket) media.Packet {
	s := k.slots[r.stream]
	p := media.Packet{Stream: r.stream, Data: r.data, End: media.NoTime, Sync: s.sync == nil || s.sync(r.data), Offset: r.off}
	base := scale(r.ts-s.origin, s.num, nanoseconds)
	if s.grid > 0 && r.frame == 0 {
		// A block time has the resolution of the timestamp scale. When the
		// packets are as long as the first one, their times are multiples of
		// that length, which the block time rounds to within one unit.
		if k := scale(base, 1, uint64(s.grid)); abs64(base-k*s.grid) <= s.tol {
			base = k * s.grid
		}
	}
	if r.frame == 0 {
		k.acc, k.accOK = 0, true
	}
	dur := media.NoTime
	if s.timer != nil {
		if v, ok := s.timer(r.data); ok {
			dur = v
		}
	}
	if dur == media.NoTime && r.blockDur >= 0 && r.frames == 1 {
		dur = scale(r.blockDur, s.num, nanoseconds)
	}
	if dur == media.NoTime && s.defNS > 0 {
		dur = scale(s.defNS, s.tb, nanoseconds)
	}
	p.PTS = base
	if r.frame > 0 {
		switch {
		case s.timer != nil && k.accOK:
			p.PTS = base + k.acc
		case s.defNS > 0:
			p.PTS = base + scale(int64(r.frame)*s.defNS, s.tb, nanoseconds)
		default:
			p.PTS = media.NoTime
		}
	}
	if dur != media.NoTime && k.accOK {
		k.acc += dur
	} else {
		k.accOK = false
	}
	p.Duration = dur
	if pad := r.padNS; pad != 0 && pad != math.MinInt64 {
		trim := scale(max(pad, -pad), s.tb, nanoseconds)
		if dur != media.NoTime {
			trim = min(trim, dur)
		}
		switch {
		case pad < 0 && r.frame == 0:
			p.TrimStart = trim
		case pad > 0 && r.frame == r.frames-1:
			p.TrimEnd = trim
		}
	}
	return p
}

func abs64(x int64) int64 { return max(x, -x) }
