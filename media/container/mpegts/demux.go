package mpegts

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	pidPAT  = 0x0000
	pidNull = 0x1FFF

	// ptsRate is the clock of the PTS, ISO/IEC 13818-1 clause 2.4.3.7.
	ptsRate = 90000

	// scanBytes bounds what opening reads to find the program and the first
	// access units of its audio streams, and graceBytes how much more it reads
	// for the other audio streams once one has begun.
	scanBytes  = 4 << 20
	graceBytes = 512 << 10

	// maxGarbage bounds the bytes skipped while looking for packet sync again.
	maxGarbage = 1 << 20

	maxPIDs = 32
)

// NewDemuxer implements media.DemuxContainer. It reads ahead until the first
// program's audio streams are described, as the package comment says.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.TrackSelected {
		return nil, errorf("%w", media.ErrTrackSelectionUnsupported)
	}
	if in.Reader == nil {
		return nil, errorf("nil input")
	}
	br := bufio.NewReaderSize(in.Reader, probeWindow)
	head, err := br.Peek(probeWindow)
	atEnd := err != nil
	if err != nil && !errors.Is(err, io.EOF) && len(head) == 0 {
		return nil, errorf("%w", err)
	}
	g, ok := findSync(head, atEnd)
	if !ok {
		if len(head) < probeMinimum*packetSize && atEnd {
			return nil, errorf("%w", io.ErrUnexpectedEOF)
		}
		return nil, media.Corruptf("mpegts: no transport stream packets")
	}
	if _, err := br.Discard(g.start); err != nil {
		return nil, errorf("%w", err)
	}
	d := &demuxer{
		ctx:    ctx,
		r:      br,
		stride: g.stride,
		sync:   g.sync,
		limit:  o.PacketLimit,
		pids:   make(map[uint16]*pid),
	}
	if err := d.open(); err != nil {
		if cancelled := ctx.Err(); cancelled != nil {
			return nil, cancelled
		}
		return nil, err
	}
	return d, nil
}

// pid states.
const (
	pending = iota // Waiting for enough access units to describe the stream.
	active         // Described, and its units are queued.
	dead           // Not decodable, or finished with an error.
)

// kind selects how an elementary stream is split.
type kind uint8

const (
	kindMPEG kind = iota + 1
	kindADTS
	kindLATM
	kindAC3
)

// PES states.
const (
	pesIdle   = iota // Waiting for a PES packet to start.
	pesHeader        // Collecting a PES packet header.
	pesBody          // Passing a PES packet's payload on.
)

// pid is the state of one elementary stream.
type pid struct {
	id     uint16
	kind   kind
	fr     framer
	status int
	index  int // Stream index, when active.

	// Transport layer, clause 2.4.3.3.
	haveCC bool
	lastCC uint8
	dup    bool // The one allowed duplicate was seen.

	// PES layer, clause 2.4.3.6.
	pes    int
	hdr    []byte
	remain int // Payload bytes left in a PES packet, or -1 when unbounded.
	fed    int64
	marks  []mark
	unwrap unwrapper

	// Timing. anchor is the PTS of the last anchoring unit, in 90 kHz ticks
	// from the first PTS, and since the samples that follow it.
	anchored bool
	anchor   int64
	since    int64
	haveEnd  bool
	lastEnd  int64

	lead []rec // Units waiting for the stream to be described.
}

// mark is the start of a PES packet's payload in the bytes fed to a framer.
type mark struct {
	at   int64
	pts  int64 // 90 kHz ticks from the first PTS.
	has  bool
	used bool
}

// unwrapper extends 33-bit PTS values to a signed 64-bit count, by taking
// each value to be the nearest one to the last.
type unwrapper struct {
	raw, abs int64
	ok       bool
}

// rec is an access unit with its time still in 90 kHz and samples, because
// the stream's rate is not known until it is described.
type rec struct {
	data, hdr []byte
	anchored  bool
	fresh     bool // The unit starts a PES packet's timing.
	anchor    int64
	since     int64
	dur       int64
}

// queued is a unit ready for ReadPacket, its bytes in the demuxer's arena.
type queued struct {
	stream, off, n int
	pts, dur       int64
}

type demuxer struct {
	ctx    context.Context
	r      *bufio.Reader
	stride int
	sync   int
	limit  int

	// Program-specific information.
	pat, pmtR  sectionReader
	havePAT    bool
	program    uint16
	pmtPID     uint16
	pmtSeen    bool
	lastPMT    []byte
	audioPIDs  map[uint16]bool // Audio streams of the PMT that no decoder handles.
	unsupport  int
	reason     error
	pids       map[uint16]*pid
	order      []*pid
	streams    []media.Stream
	haveBase   bool
	baseRaw    int64
	scanned    int64
	firstFound int64 // Bytes read when the first stream was described.

	out       []queued
	head      int
	arena     []byte
	delivered int

	// Counters of the discontinuities seen, for tests.
	lostSync, gaps, jumps int

	err    error // The error to return after the queued units.
	eof    bool
	done   bool
	closed bool
}

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

func (d *demuxer) Metadata() tag.Metadata { return tag.Metadata{} }

func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// open reads ahead until the audio streams of the first program are described.
func (d *demuxer) open() error {
	for !d.ready() {
		if d.scanned >= scanBytes {
			d.describeAll(true)
			break
		}
		if err := d.step(); err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}
	if len(d.streams) > 0 {
		return nil
	}
	if d.err != nil {
		return d.err
	}
	switch {
	case !d.pmtSeen && d.eof:
		return errorf("%w: no program map table", io.ErrUnexpectedEOF)
	case !d.pmtSeen:
		return errorf("%w: no program map table in the first %d bytes", media.ErrNoAudio, scanBytes)
	case d.unsupport > 0:
		return errorf("%w: %v", media.ErrUnsupported, d.reason)
	}
	return errorf("%w", media.ErrNoAudio)
}

// ready reports whether opening has what it needs.
func (d *demuxer) ready() bool {
	if !d.pmtSeen {
		return false
	}
	waiting := 0
	for _, p := range d.order {
		if p.status == pending {
			waiting++
		}
	}
	if waiting == 0 {
		return true
	}
	return len(d.streams) > 0 && d.scanned-d.firstFound >= graceBytes
}

// ReadPacket implements media.Demuxer.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.head == len(d.out) {
		d.out, d.head, d.arena = d.out[:0], 0, d.arena[:0]
	}
	for d.head == len(d.out) {
		if d.err != nil {
			return media.Packet{}, d.err
		}
		if d.done {
			return media.Packet{}, io.EOF
		}
		if err := d.step(); err != nil {
			if err != io.EOF {
				d.err = err
			}
		}
	}
	if d.limit > 0 && d.delivered >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	q := d.out[d.head]
	d.head++
	d.delivered++
	return media.Packet{
		Stream:   q.stream,
		Data:     d.arena[q.off : q.off+q.n : q.off+q.n],
		PTS:      q.pts,
		Duration: q.dur,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}, nil
}

// step reads and handles one transport packet. It returns io.EOF after the
// end of the input, once everything is flushed.
func (d *demuxer) step() error {
	if d.eof {
		d.done = true
		return io.EOF
	}
	if d.scanned&0xFFFF < packetSize {
		if err := d.ctx.Err(); err != nil {
			return err
		}
	}
	b, err := d.r.Peek(d.stride)
	if len(b) < d.stride {
		if err != nil && !errors.Is(err, io.EOF) {
			if cancelled := d.ctx.Err(); cancelled != nil {
				return cancelled
			}
			return errorf("%w", err)
		}
		// A packet cut short at the end of the input is dropped.
		d.finish()
		return io.EOF
	}
	if b[d.sync] != syncByte {
		if err := d.resync(); err != nil {
			if err == io.EOF {
				d.finish()
			}
			return err
		}
		return nil
	}
	d.packet(b[d.sync : d.sync+packetSize])
	_, _ = d.r.Discard(d.stride)
	d.scanned += int64(d.stride)
	return nil
}

// resync skips bytes up to the next place where sync bytes stand at the
// packet stride, and drops the partial PES packets, since bytes are gone.
func (d *demuxer) resync() error {
	d.lostSync++
	for _, p := range d.order {
		p.gap()
	}
	d.pat.reset()
	d.pmtR.reset()
	for skipped := 0; skipped < maxGarbage; skipped++ {
		if _, err := d.r.Discard(1); err != nil {
			return io.EOF
		}
		d.scanned++
		b, _ := d.r.Peek(d.stride + d.sync + 1)
		if len(b) < d.stride {
			return io.EOF
		}
		if b[d.sync] == syncByte && (len(b) <= d.stride+d.sync || b[d.stride+d.sync] == syncByte) {
			return nil
		}
	}
	return media.Corruptf("mpegts: lost packet sync")
}

// finish flushes every stream at the end of the input.
func (d *demuxer) finish() {
	d.eof = true
	for _, p := range d.order {
		if p.status == dead {
			continue
		}
		d.drain(p, true)
	}
	d.describeAll(true)
	d.done = true
}

// packet handles one transport packet of 188 bytes, clause 2.4.3.2.
func (d *demuxer) packet(pkt []byte) {
	id := uint16(pkt[1]&0x1F)<<8 | uint16(pkt[2])
	var p *pid
	var psi *sectionReader
	switch {
	case id == pidNull:
		return
	case id == pidPAT:
		psi = &d.pat
	case d.havePAT && id == d.pmtPID:
		psi = &d.pmtR
	default:
		if p = d.pids[id]; p == nil {
			return
		}
	}
	start := pkt[1]&0x40 != 0
	control := pkt[3] >> 4 & 3
	if control == 0 {
		return // Reserved: decoders discard these (clause 2.4.3.3).
	}
	if pkt[1]&0x80 != 0 { // transport_error_indicator.
		if p != nil {
			p.gap()
			d.gaps++
		} else {
			psi.reset()
		}
		return
	}
	payload := pkt[4:]
	discontinuity := false
	if control&2 != 0 { // Adaptation field, clause 2.4.3.4.
		n := int(pkt[4])
		if 5+n > len(pkt) {
			return
		}
		discontinuity = n > 0 && pkt[5]&0x80 != 0
		payload = pkt[5+n:]
	}
	if p != nil {
		if d.continuity(p, pkt[3]&15, control&1 != 0, discontinuity) {
			return
		}
	}
	if control&1 == 0 || len(payload) == 0 {
		return
	}
	if psi != nil {
		if psi == &d.pat {
			psi.push(payload, start, d.onPAT)
		} else {
			psi.push(payload, start, d.onPMT)
		}
		return
	}
	if pkt[3]>>6 != 0 {
		// Scrambled data cannot be decoded, and leaves a hole in the stream.
		p.gap()
		d.gaps++
		return
	}
	d.pesPayload(p, payload, start)
}

// continuity applies the continuity_counter rules of clause 2.4.3.3. It
// reports that the packet is a duplicate and to be dropped.
func (d *demuxer) continuity(p *pid, cc uint8, payload, discontinuity bool) (duplicate bool) {
	if discontinuity {
		d.gaps++
		p.gap()
		p.haveCC = false
	}
	if !payload {
		return false
	}
	if p.haveCC {
		switch {
		case cc == p.lastCC && !p.dup:
			p.dup = true // The one duplicate packet the standard allows.
			return true
		case cc == (p.lastCC+1)&15:
			p.dup = false
		default:
			d.gaps++
			p.gap()
			p.dup = false
		}
	}
	p.haveCC, p.lastCC = true, cc
	return false
}

// gap drops the partial PES packet and the partial access unit, after packets
// were lost.
func (p *pid) gap() {
	p.pes = pesIdle
	p.hdr = p.hdr[:0]
	p.remain = 0
	p.marks = p.marks[:0]
	p.fed = 0
	p.anchored = false
	p.haveEnd = false
	if p.fr != nil {
		p.fr.reset()
	}
}

// onPAT handles a program association section, clause 2.4.4.3.
func (d *demuxer) onPAT(raw []byte) {
	s, err := parseSection(raw)
	if err != nil || !s.current || s.tableID != tablePAT {
		return
	}
	programs, err := parsePAT(s)
	if err != nil {
		return
	}
	for _, pr := range programs {
		if pr.number == 0 { // The network PID.
			continue
		}
		if !d.havePAT || pr.number == d.program {
			if d.havePAT && pr.pid != d.pmtPID {
				d.pmtR.reset()
				d.lastPMT = nil
			}
			d.havePAT, d.program, d.pmtPID = true, pr.number, pr.pid
		}
		return // The first program.
	}
}

// onPMT handles a program map section, clause 2.4.4.8.
func (d *demuxer) onPMT(raw []byte) {
	if bytes.Equal(raw, d.lastPMT) {
		return
	}
	s, err := parseSection(raw)
	if err != nil || !s.current || s.tableID != tablePMT || s.idExt != d.program {
		return
	}
	streams, err := parsePMT(s)
	if err != nil {
		return
	}
	d.lastPMT = append(d.lastPMT[:0], raw...)
	d.pmtSeen = true
	for _, es := range streams {
		if es.pid == pidPAT || es.pid == pidNull || es.pid == d.pmtPID || d.pids[es.pid] != nil || d.audioPIDs[es.pid] {
			continue
		}
		k, isAudio, why := classify(es)
		switch {
		case k != 0 && len(d.pids) < maxPIDs:
			p := &pid{id: es.pid, kind: k, fr: newFramer(k)}
			if p.fr == nil {
				d.skip(es.pid, media.Unsupportedf("mpegts: stream type %#02x is not available in this build", es.streamType))
				continue
			}
			d.pids[es.pid] = p
			d.order = append(d.order, p)
		case isAudio:
			d.skip(es.pid, media.Unsupportedf("mpegts: %s", why))
		}
	}
}

// skip notes an audio stream that cannot be decoded.
func (d *demuxer) skip(id uint16, why error) {
	if d.audioPIDs == nil {
		d.audioPIDs = make(map[uint16]bool)
	}
	d.audioPIDs[id] = true
	d.unsupport++
	if d.reason == nil {
		d.reason = why
	}
}

// classify maps a program map entry to the way its stream is split. isAudio
// is true for audio of a type the demuxer does not support, with why naming it.
// The stream types are those of ITU-T H.222.0 table 2-34, and ATSC A/52 for
// 0x81 and 0x87. DVB signals AC-3 and E-AC-3 in private PES data with the
// descriptors 0x6A and 0x7A of ETSI EN 300 468 annex D.
func classify(es esInfo) (k kind, isAudio bool, why string) {
	switch es.streamType {
	case 0x03, 0x04:
		return kindMPEG, true, ""
	case 0x0F:
		return kindADTS, true, ""
	case 0x11:
		return kindLATM, true, ""
	case 0x81, 0x87:
		return kindAC3, true, ""
	case 0x1C:
		return 0, true, "MPEG-4 audio without a transport syntax (stream type 0x1C)"
	case 0x06:
		switch {
		case hasDescriptor(es.descriptors, 0x6A), hasDescriptor(es.descriptors, 0x7A):
			return kindAC3, true, ""
		case hasDescriptor(es.descriptors, 0x7B):
			return 0, true, "DTS audio in private PES data"
		case hasDescriptor(es.descriptors, 0x7C):
			return 0, true, "AAC audio in private PES data"
		}
	}
	return 0, false, ""
}

func newFramer(k kind) framer {
	switch k {
	case kindMPEG:
		return mpegFramer()
	case kindADTS:
		return adtsFramer()
	case kindAC3:
		return ac3Framer()
	case kindLATM:
		return newLATMFramer()
	}
	return nil
}

// pesPayload passes the payload of a packet of an elementary stream through the
// PES layer, clauses 2.4.3.6 and 2.4.3.7.
func (d *demuxer) pesPayload(p *pid, b []byte, start bool) {
	if p.status == dead {
		return
	}
	if start {
		p.pes, p.hdr, p.remain = pesHeader, p.hdr[:0], 0
	}
	for len(b) > 0 {
		switch p.pes {
		case pesIdle:
			return
		case pesHeader:
			want := pesHeaderLength(p.hdr)
			take := min(len(b), max(want, 6)-len(p.hdr))
			p.hdr, b = append(p.hdr, b[:take]...), b[take:]
			if len(p.hdr) < 6 {
				return
			}
			if want = pesHeaderLength(p.hdr); len(p.hdr) < want {
				continue
			}
			if !d.pesStart(p) {
				p.gap()
				return
			}
			p.pes = pesBody
		case pesBody:
			n := len(b)
			if p.remain >= 0 {
				n = min(n, p.remain)
			}
			if n > 0 {
				p.fr.feed(b[:n])
				p.fed += int64(n)
				d.drain(p, false)
			}
			b = b[n:]
			if p.remain >= 0 {
				if p.remain -= n; p.remain == 0 {
					p.pes = pesIdle
				}
			}
		}
	}
}

// hasOptionalHeader reports whether a PES packet of the stream_id carries the
// optional PES header, clause 2.4.3.7.
func hasOptionalHeader(id byte) bool {
	switch id {
	case 0xBC, 0xBE, 0xBF, 0xF0, 0xF1, 0xFF, 0xF2, 0xF8:
		return false
	}
	return true
}

// pesHeaderLength is the length of the PES header up to its payload, or the
// length known so far, that is 6 until the stream_id and header length are in.
func pesHeaderLength(h []byte) int {
	switch {
	case len(h) < 6 || !hasOptionalHeader(h[3]):
		return 6
	case len(h) < 9:
		return 9
	}
	return 9 + int(h[8])
}

// pesStart reads a complete PES header and starts its payload. It reports false
// for a PES packet to skip.
func (d *demuxer) pesStart(p *pid) bool {
	h := p.hdr
	if h[0] != 0 || h[1] != 0 || h[2] != 1 {
		return false
	}
	length := int(h[4])<<8 | int(h[5])
	var m mark
	if hasOptionalHeader(h[3]) {
		if h[6]&0xC0 != 0x80 || h[6]&0x30 != 0 { // marker bits, PES_scrambling_control.
			return false
		}
		if flags := h[7] >> 6; flags&2 != 0 && len(h) >= 14 && h[8] >= 5 {
			// The PTS is 33 bits in 5 bytes, with marker bits, clause 2.4.3.7.
			b := h[9:14]
			if b[0]>>4 == flags && b[0]&1 == 1 && b[2]&1 == 1 && b[4]&1 == 1 {
				pts := int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
				m.pts, m.has = d.relative(p, pts), true
			}
		}
	}
	p.remain = -1
	if length != 0 {
		// PES_packet_length counts the bytes after itself.
		if p.remain = length - (len(h) - 6); p.remain < 0 {
			return false
		}
	}
	m.at = p.fed
	if len(p.marks) >= 64 {
		p.marks = p.marks[:copy(p.marks, p.marks[len(p.marks)-32:])]
	}
	p.marks = append(p.marks, m)
	return true
}

// relative unwraps a 33-bit PTS and returns it in ticks from the first PTS
// of the stream's program.
func (d *demuxer) relative(p *pid, pts int64) int64 {
	if !d.haveBase {
		d.haveBase, d.baseRaw = true, pts
	}
	if !p.unwrap.ok {
		p.unwrap = unwrapper{raw: d.baseRaw, abs: d.baseRaw, ok: true}
	}
	const wrap = 1 << 33
	delta := pts - p.unwrap.raw
	if delta > wrap/2 {
		delta -= wrap
	} else if delta < -wrap/2 {
		delta += wrap
	}
	p.unwrap.abs += delta
	p.unwrap.raw = pts
	return p.unwrap.abs - d.baseRaw
}

// markFor returns the PES start that times the unit beginning at start,
// the latest one that is not after it, and forgets the earlier ones.
func (p *pid) markFor(start int64) *mark {
	if len(p.marks) == 0 {
		return nil
	}
	if start < 0 {
		// The framer cannot tell where the unit began: take the newest PES.
		p.marks = p.marks[len(p.marks)-1:]
		return &p.marks[0]
	}
	for len(p.marks) > 1 && p.marks[1].at <= start {
		p.marks = p.marks[1:]
	}
	if p.marks[0].at > start {
		return nil
	}
	return &p.marks[0]
}

// drain takes the units a stream's framer has.
func (d *demuxer) drain(p *pid, final bool) {
	for p.status != dead {
		u, err := p.fr.next(final)
		if err != nil {
			d.unitError(p, err)
			if p.kind == kindLATM {
				return
			}
			continue
		}
		if u.data == nil {
			return
		}
		r := rec{data: u.data, hdr: u.hdr, dur: u.dur}
		if m := p.markFor(u.start); m != nil && !m.used {
			m.used = true
			if m.has {
				p.anchored, p.anchor, p.since = true, m.pts, 0
				r.fresh = true
			}
		}
		r.anchored, r.anchor, r.since = p.anchored, p.anchor, p.since
		p.since += u.dur
		if p.status == pending {
			r.data, r.hdr = bytes.Clone(r.data), bytes.Clone(r.hdr)
			p.lead = append(p.lead, r)
			d.describe(p, false)
			continue
		}
		d.queue(p, r)
	}
}

// unitError ends a stream whose framer gave up. A stream that changed its
// format after units that describe it keeps them, and then fails.
func (d *demuxer) unitError(p *pid, err error) {
	switch {
	case errors.Is(err, errFormatChange):
		if p.status == pending {
			d.describe(p, true)
		}
		if d.err == nil {
			d.err = errorf("%w", err)
		}
	case errors.Is(err, media.ErrUnsupported):
		if p.status == pending {
			d.unsupport++
			if d.reason == nil {
				d.reason = err
			}
		} else if d.err == nil {
			d.err = err
		}
	default:
		return // Corrupt data: the framer looks for the next unit.
	}
	p.status, p.lead = dead, nil
}

// describeAll describes the streams that have units, with what they have.
func (d *demuxer) describeAll(force bool) {
	for _, p := range d.order {
		if p.status == pending {
			d.describe(p, force)
		}
	}
}

// describe builds the stream of a pid once it has the units the mapping
// needs, or with what it has when force is set.
func (d *demuxer) describe(p *pid, force bool) {
	need := 1
	if p.kind == kindADTS || p.kind == kindLATM {
		need = heaac.ProbePackets
	}
	if len(p.lead) == 0 || len(p.lead) < need && !force {
		return
	}
	native := media.NativeStream{}
	first := p.lead[0]
	switch p.kind {
	case kindADTS:
		native.ID = nativeADTS
	case kindLATM:
		native.ID = nativeLATM
	case kindMPEG:
		native.ID = nativeMPEG
	case kindAC3:
		native.ID = nativeAC3
		if dolby.IsEnhanced(first.data) {
			native.ID = nativeEAC3
		}
	}
	if p.kind == kindAC3 {
		native.Headers = [][]byte{first.data}
	} else {
		native.Headers = [][]byte{first.hdr}
		for _, r := range p.lead[:min(need, len(p.lead))] {
			native.Headers = append(native.Headers, r.data)
		}
	}
	stream, match := media.Identify(Name, native)
	if match != media.Matched {
		d.unitError(p, media.Unsupportedf("mpegts: no mapping for PID %#x", p.id))
		return
	}
	p.index = len(d.streams)
	d.streams = append(d.streams, stream)
	if len(d.streams) == 1 {
		d.firstFound = d.scanned
	}
	p.status = active
	lead := p.lead
	p.lead = nil
	for _, r := range lead {
		d.queue(p, r)
	}
}

// queue converts a unit's time to the stream's ticks and queues it.
func (d *demuxer) queue(p *pid, r rec) {
	rate := int64(d.streams[p.index].TimeBase)
	pts := media.NoTime
	if r.anchored {
		// Round to nearest, ticks of 90 kHz to samples.
		pts = floorDiv(r.anchor*rate+ptsRate/2, ptsRate) + r.since
		if r.fresh && p.haveEnd && abs(pts-p.lastEnd) > rate {
			d.jumps++
		}
		p.lastEnd, p.haveEnd = pts+r.dur, true
	}
	off := len(d.arena)
	d.arena = append(d.arena, r.data...)
	d.out = append(d.out, queued{stream: p.index, off: off, n: len(r.data), pts: pts, dur: r.dur})
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
