package matroska

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// maxLeadScan bounds the packets read to give the mappings their first
// packets.
const maxLeadScan = 4096

// demuxer yields the packets of every audio track.
type demuxer struct {
	*shared
	k       *cursor
	streams []media.Stream
	meta    tag.Metadata
	limit   int
	read    int
	closed  bool
}

// seekDemuxer adds seeking and lengths to a demuxer over a random-access
// input.
type seekDemuxer struct {
	*demuxer
	at     io.ReaderAt
	size   int64
	counts map[int]int64
	known  map[int]bool
	vorbis map[int][]vorbisEntry // Exact Vorbis positions, built on the first seek.
}

var (
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
	_ media.StreamLengther = (*seekDemuxer)(nil)
)

// NewDemuxer implements media.DemuxContainer.
//
// Streams are the enabled audio tracks, tracks flagged default first and each
// group in file order, and packets of all tracks come in file order. Ticks are
// the sample rate of the codec, or the core rate for HE-AAC. CodecDelay becomes
// [media.Stream.PreSkip], and DiscardPadding becomes [media.Packet.TrimStart] or
// [media.Packet.TrimEnd] of the first or last frame of its block.
//
// With random access, the index built for a file without Cues also finds tags
// and attachments after the last cluster, and frame counts add up the packet
// lengths of codecs whose length is exact.
//
// Tags become file metadata when they target the album, the segment or all
// tracks, and the metadata of a stream when they name its TrackUID. Attachments
// with an image type become artwork.
//
// An ALAC track keeps the 24-byte ALACSpecificConfig in CodecPrivate, which is
// [media.Stream.Config]. A CodecPrivate that still has the 12-byte atom header
// in front is read as well.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if o.TrackSelected {
		return nil, fmt.Errorf("matroska: %w", media.ErrTrackSelectionUnsupported)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if in.Reader == nil && !in.RandomAccess() {
		return nil, fmt.Errorf("matroska: nil input")
	}
	c := newInput(in)
	f, err := readHead(ctx, c, o)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, fmt.Errorf("matroska: %w", err)
	}
	var source io.ReaderAt
	if c.random() {
		source = tagdata.WithReadContext(ctx, in.At)
		if err := f.walk(ctx, source, in.Size, o.Metadata != media.MetadataNone); err != nil {
			return nil, fmt.Errorf("matroska: %w", err)
		}
		slices.SortStableFunc(f.cues, func(a, b cue) int { return int(a.time - b.time) })
	}
	sh := &shared{ctx: ctx, f: f}
	d := &demuxer{shared: sh, k: newCursor(sh, c), limit: o.PacketLimit}
	d.meta = f.fileMetadata(o.Metadata)

	var tracks []*track
	for _, t := range f.tracks {
		if t.kind == trackTypeAudio && t.enabled {
			tracks = append(tracks, t)
		}
	}
	slices.SortStableFunc(tracks, func(a, b *track) int {
		switch {
		case a.isDefault == b.isDefault:
			return 0
		case a.isDefault:
			return -1
		}
		return 1
	})
	leads := make([][][]byte, len(tracks))
	need := make([]int, len(tracks))
	wanted := 0
	for i, t := range tracks {
		sh.slots = append(sh.slots, &slot{number: t.number, skip: t.encoded})
		if !t.encoded {
			need[i] = max(1, leadInFor(t.codecID))
			wanted = max(wanted, need[i])
		}
	}
	if wanted > 0 {
		d.collect(leads, need, sh.slots)
	}
	for i, t := range tracks {
		s := identify(t, f, leads[i])
		s.Metadata = f.trackMetadata(t, o.Metadata)
		sl := sh.slots[i]
		sl.tb = uint64(s.TimeBase)
		sl.num = uint64(f.scale) * sl.tb
		sl.defNS = t.defaultDurNS
		sl.timer, _ = timingFor(s)
		sl.sync = syncFor(s)
		sl.tol = scale(1, sl.num, nanoseconds) + 1
		if sl.timer != nil && len(leads[i]) > 0 {
			if n, ok := sl.timer(leads[i][0]); ok && n > 0 {
				sl.grid = n
			}
		}
		d.streams = append(d.streams, s)
	}
	if !c.random() {
		return d, nil
	}
	return &seekDemuxer{demuxer: d, at: source, size: in.Size, counts: map[int]int64{}, known: map[int]bool{}}, nil
}

// collect reads packets ahead until each track has the packets its mapping
// asked for, or the file or the scan limit ends. The packets wait in the
// cursor for ReadPacket.
func (d *demuxer) collect(leads [][][]byte, need []int, slots []*slot) {
	k := d.k
	done := func() bool {
		for i := range need {
			if len(leads[i]) < need[i] {
				return false
			}
		}
		return true
	}
	for n := 0; n < maxLeadScan && !done(); n++ {
		raw, err := k.nextRaw()
		if err != nil {
			return
		}
		if len(leads[raw.stream]) == 0 {
			slots[raw.stream].origin = raw.ts
		}
		raw.data = bytes.Clone(raw.data)
		k.pending = append(k.pending, raw)
		if len(leads[raw.stream]) < need[raw.stream] {
			leads[raw.stream] = append(leads[raw.stream], raw.data)
		}
	}
}

// identify builds the stream of a track with the mappings.
func identify(t *track, f *file, lead [][]byte) media.Stream {
	channels := t.channels
	rate := 0
	if t.validAudio {
		rate = int(t.rate)
	} else {
		channels = 0
	}
	n := media.NativeStream{
		ID:      t.codecID,
		Headers: append([][]byte{t.private}, lead...),
		Format: audio.Format{
			RateHz:   rate,
			Layout:   audio.LayoutFromMask(max(channels, 0), 0),
			Encoding: audio.Encoding{Bits: t.bitDepth},
		},
		Delay: t.delayNS,
	}
	s, match := media.Identify(Name, n)
	if match != media.Matched || t.encoded {
		s = media.Stream{NativeID: t.codecID, Format: n.Format, TimeBase: rate, Frames: media.NoTime}
	}
	if s.NativeID == "" {
		s.NativeID = t.codecID
	}
	if s.TimeBase <= 0 {
		s.TimeBase = int(max(1, nanoseconds/f.scale))
	}
	if s.PreSkip == 0 && t.delayNS != 0 {
		s.PreSkip = scale(t.delayNS, uint64(s.TimeBase), nanoseconds)
	}
	return s
}

// fileMetadata gathers the tags of the file.
func (f *file) fileMetadata(mode media.MetadataMode) tag.Metadata {
	if mode == media.MetadataNone {
		return tag.Metadata{}
	}
	var r tagdata.Result
	if f.hasTitle {
		r.Texts = append(r.Texts, tag.SourceTag{
			Key:       tag.Title,
			Namespace: infoNamespace, Name: "TITLE", Values: []string{f.title}, Scope: tag.ScopeFile,
		})
	}
	for _, g := range f.groups {
		if g.all() {
			r.Texts = append(r.Texts, g.texts...)
		}
	}
	r.Texts = append(r.Texts, tag.SourceTag{
		Namespace: docNamespace, Name: "DocType", Values: []string{f.docType}, Scope: tag.ScopeFile,
	})
	if mode == media.MetadataAll {
		r.Pictures = f.artwork
	}
	return r.Metadata()
}

// trackMetadata gathers the tags that name one track.
func (f *file) trackMetadata(t *track, mode media.MetadataMode) tag.Metadata {
	if mode == media.MetadataNone {
		return tag.Metadata{}
	}
	var r tagdata.Result
	for _, g := range f.groups {
		if !g.all() && slices.Contains(g.uids, t.uid) {
			r.Texts = append(r.Texts, g.texts...)
		}
	}
	return r.Metadata()
}

// Streams implements media.Demuxer.
func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata implements media.MetadataSource.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates implements media.MetadataSource.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

// Close implements media.Demuxer.
func (d *demuxer) Close() error {
	d.closed = true
	d.k.buf, d.k.pending = nil, nil
	return nil
}

// ReadPacket implements media.Demuxer.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	var raw rawPacket
	if k := d.k; len(k.pending) > 0 {
		raw, k.pending = k.pending[0], k.pending[1:]
	} else {
		var err error
		if raw, err = k.nextRaw(); err != nil {
			if cerr := d.ctx.Err(); cerr != nil {
				return media.Packet{}, cerr
			}
			if err != io.EOF {
				err = fmt.Errorf("matroska: %w", err)
			}
			return media.Packet{}, err
		}
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, fmt.Errorf("matroska: %w: %d packets", media.ErrPacketLimit, d.limit)
	}
	d.read++
	return d.k.finalize(raw), nil
}
