package mp4

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// NewDemuxer implements media.DemuxContainer. The input needs random access,
// because the movie box can follow the media data.
//
// The first enabled track comes first, and packets of all tracks come in file
// order. An edit list that presents one window of the media becomes
// [media.Stream.PreSkip] and [media.Stream.Frames]. When the edit list's length
// in the movie timescale is not a whole number of media ticks, the stream's ticks
// are finer than the track's, at the least common multiple of the two
// timescales, and the edit stays exact. Without an edit list an Opus track takes
// its pre-skip from the dOps box.
//
// For AAC and ALAC, which have a fixed packet length, packet times come from the
// packet index rather than the sample table, because a seek must match the
// decoder's output position. A file without a sample table, as some ALAC files
// are, then seeks as well, with an unknown length. The iTunes metadata items of
// the movie box, including cover art, are file metadata.
//
// In each case [media.Stream.Config] is the codec's canonical configuration:
//
//   - AAC from mp4a with an MPEG-4 Audio esds. Config is the
//     AudioSpecificConfig. When it leaves SBR unspecified, the mapping looks
//     for an in-band SBR extension in the first access units and makes the
//     signalling explicit.
//   - ALAC from the alac sample entry. Config is the 24-byte
//     ALACSpecificConfig.
//   - Opus from Opus. Config is the OpusHead of RFC 7845 section 5,
//     translated from the dOps box.
//   - FLAC from fLaC with a dfLa box. Config is the 34-byte STREAMINFO body,
//     and a packet is one FLAC frame.
//   - DTS from the sample entries dtsc, dtsh, dtsl and dtse of ETSI TS 102
//     114 annex E, and from mp4a entries whose esds box has a DTS object
//     type (0xA9 to 0xAC). Config is empty.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if o.TrackSelected {
		return nil, fmt.Errorf("mp4: %w", media.ErrTrackSelectionUnsupported)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !in.RandomAccess() {
		return nil, fmt.Errorf("mp4: %w", media.ErrSeekRequired)
	}
	d, err := open(ctx, in, o)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// track is one audio track and the stream that presents it.
type track struct {
	rd     *m4a.Reader
	stream int   // Index in Streams.
	scale  int64 // Ticks per second of the stream.
	k      int64 // Stream ticks per media tick.
	size   int64 // Stream ticks in an access unit of a fixed length codec, or 0.
}

type demuxer struct {
	ctx     context.Context
	input   *m4a.BoundedInput
	tracks  []*track // In stream order.
	streams []media.Stream
	meta    tag.Metadata
	buf     []byte
	limit   int
	read    int
}

var (
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func open(ctx context.Context, in media.Input, o media.DemuxOptions) (*demuxer, error) {
	input := &m4a.BoundedInput{SectionReader: io.NewSectionReader(in.At, 0, in.Size)}
	openReader := func(index int) (*m4a.Reader, error) {
		input.Remaining = m4a.MetadataReadLimit
		rd, err := m4a.NewReader(input, m4a.WithAudioTrack(index),
			m4a.WithMaxBoxBuffer(m4a.MetadataReadLimit), m4a.WithMaxSamples(m4a.SampleLimit))
		if err != nil {
			return nil, wrapError(err)
		}
		return rd, nil
	}
	first, err := openReader(0)
	if err != nil {
		return nil, err
	}
	list := first.Tracks()
	readers := make([]*m4a.Reader, len(list))
	readers[0] = first
	for i := 1; i < len(list); i++ {
		if readers[i], err = openReader(i); err != nil {
			return nil, err
		}
	}

	// The default track comes first. It is the first enabled one.
	def := 0
	for i, t := range list {
		if t.Enabled {
			def = i
			break
		}
	}
	d := &demuxer{ctx: ctx, input: input, buf: make([]byte, 4096), limit: o.PacketLimit}
	order := make([]int, 0, len(list))
	order = append(order, def)
	for i := range list {
		if i != def {
			order = append(order, i)
		}
	}
	for _, i := range order {
		t := &track{rd: readers[i], stream: len(d.tracks)}
		st, k, err := d.describe(t.rd)
		if err != nil {
			return nil, err
		}
		t.scale, t.k = int64(st.TimeBase), k
		t.size = packetTicks(st, int64(t.rd.Info().Timescale)) * k
		d.tracks = append(d.tracks, t)
		d.streams = append(d.streams, st)
	}
	if o.Metadata != media.MetadataNone {
		// Malformed tags keep what was read.
		tags, _ := box.ReadTags(in.At, in.Size, d.tracks[0].rd.Info().TrackOffset)
		if o.Metadata == media.MetadataTextOnly {
			tags.Pictures = nil
		}
		d.meta = tags.Metadata()
	}
	return d, nil
}

// wrapError turns a reader error into one that names the package and carries
// the media sentinels.
func wrapError(err error) error {
	switch {
	case errors.Is(err, m4a.ErrSampleLimit):
		return fmt.Errorf("mp4: %w: %w", media.ErrPacketLimit, err)
	case errors.Is(err, m4a.ErrUnsupported):
		return fmt.Errorf("mp4: %w: %w", media.ErrUnsupported, err)
	}
	return fmt.Errorf("mp4: %w", err)
}

// describe builds the stream of a track from its sample entry and timing.
//
// It also returns the factor between the stream's ticks and the media ticks. An
// edit list gives its length in the movie time scale, which is not always a
// whole number of media ticks. Then the stream's time base is the least common
// multiple of the two scales, so the edit stays exact.
func (d *demuxer) describe(rd *m4a.Reader) (media.Stream, int64, error) {
	info := rd.Info()
	native := media.NativeStream{
		ID: info.Codec,
		Format: audio.Format{
			RateHz: info.EntryRate,
			Layout: audio.LayoutFromMask(info.EntryChannels, 0),
		},
	}
	if entry := dtsEntry(info.Codec, info.ObjectType); entry != "" {
		// The decoder's format comes from the first access unit.
		native.ID = entry
		lead, err := d.leadIn(rd, info.FrameCount, 1)
		if err != nil {
			return media.Stream{}, 0, err
		}
		native.Headers = append([][]byte{info.Config}, lead...)
	} else if len(info.Config) > 0 {
		native.Headers = [][]byte{info.Config}
		if info.Codec == NativeAAC {
			lead, err := d.leadIn(rd, info.FrameCount, heaac.ProbePackets)
			if err != nil {
				return media.Stream{}, 0, err
			}
			native.Headers = append(native.Headers, lead...)
		}
	}
	st, _ := media.Identify(Name, native)
	st.NativeID = info.Codec

	// Timing. The reader converts ticks to frames at the decoder's rate.
	oldBase := int64(st.TimeBase)
	if info.Timescale > 0 && info.Timescale <= math.MaxInt32 {
		st.TimeBase = int(info.Timescale)
	}
	_, _, _, timed := rd.NextTiming()
	timed = timed || info.FrameCount == 0
	switch {
	case info.Timescale == 0 || !timed:
		st.PreSkip, st.Frames = 0, media.NoTime
	case info.PresentationErr != nil:
		return media.Stream{}, 0, fmt.Errorf("mp4: track %d: %w: %w", info.TrackID, media.ErrUnsupported, info.PresentationErr)
	case info.HasEditList:
		// The edit list is authoritative.
		st.PreSkip, st.Frames = clamp(info.StartTicks), clamp(info.PresentedTicks)
	default:
		// The codec's own pre-skip, as the dOps box of Opus gives. It is in
		// ticks of the mapping's time base.
		skip := min(rescale(st.PreSkip, int64(st.TimeBase), oldBase), clamp(info.PresentedTicks))
		st.PreSkip, st.Frames = skip, clamp(info.PresentedTicks)-skip
	}
	k := int64(1)
	if timed && info.PresentationErr == nil && info.HasEditList && info.SegmentDuration > 0 &&
		info.MovieTimescale > 0 && info.Timescale > 0 &&
		info.SegmentDuration <= uint64(math.MaxInt32) &&
		int64(info.SegmentDuration)*int64(info.Timescale)%int64(info.MovieTimescale) != 0 {
		g := gcd(int64(info.MovieTimescale), int64(info.Timescale))
		if f := int64(info.MovieTimescale) / g; f*int64(info.Timescale) <= math.MaxInt32 {
			k = f
			base := int64(info.Timescale) * k
			st.TimeBase = int(base)
			st.PreSkip = clamp(info.StartTicks) * k
			length := int64(info.SegmentDuration) * (base / int64(info.MovieTimescale))
			st.Frames = min(length, clamp(info.MediaTicks)*k-st.PreSkip)
			st.Frames = max(st.Frames, 0)
		}
	}
	return st, k, nil
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// leadIn reads the first access units of a track, up to want of them, to look
// for SBR that only the stream signals or to tell a DTS decoder's format, and
// rewinds.
func (d *demuxer) leadIn(rd *m4a.Reader, frames, want int) ([][]byte, error) {
	var lead [][]byte
	buf := make([]byte, 4096)
	for range min(want, frames) {
		d.input.Remaining = m4a.PacketReadLimit
		n, err := rd.ReadFrameInto(buf)
		if errors.Is(err, io.ErrShortBuffer) && n <= m4a.PacketReadLimit {
			buf = make([]byte, n)
			n, err = rd.ReadFrameInto(buf)
		}
		if err != nil {
			return nil, wrapError(err)
		}
		lead = append(lead, append([]byte(nil), buf[:n]...))
	}
	if frames > 0 {
		if err := rd.SeekSample(0); err != nil {
			return nil, wrapError(err)
		}
	}
	return lead, nil
}

func clamp(v uint64) int64 { return int64(min(v, math.MaxInt64)) }

// rescale converts v from ticks of a time base of from per second to one of to,
// rounding to nearest.
func rescale(v, to, from int64) int64 {
	if from == to || from <= 0 || to <= 0 || v <= 0 {
		return v
	}
	q, ok := audio.Rescale(v, uint64(to), uint64(from), audio.RoundNearest)
	if !ok {
		return math.MaxInt64
	}
	return q
}

// Streams implements media.Demuxer.
func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata implements media.MetadataSource.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates implements media.MetadataSource.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

// Close implements media.Demuxer.
func (d *demuxer) Close() error { return nil }

// ReadPacket implements media.Demuxer. It returns the access unit that comes
// first in the file, among the tracks that have one left.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	var next *track
	var at int64
	for _, t := range d.tracks {
		if offset, ok := t.rd.NextOffset(); ok && (next == nil || offset < at) {
			next, at = t, offset
		}
	}
	if next == nil {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, fmt.Errorf("mp4: %w: %d packets", media.ErrPacketLimit, d.limit)
	}
	p := media.Packet{
		Stream: next.stream,
		PTS:    media.NoTime, Duration: media.NoTime, End: media.NoTime,
		Sync:   true,
		Offset: at,
	}
	dts, duration, offset, ok := next.rd.NextTiming()
	switch {
	case next.size > 0:
		// The codec fixes the length, whatever the sample table says.
		p.PTS, p.Duration = int64(next.rd.NextSample())*next.size+offset*next.k, next.size
		if ok && int64(duration)*next.k < next.size {
			p.Duration = int64(duration) * next.k
		}
	case ok:
		p.PTS, p.Duration = (int64(dts)+offset)*next.k, int64(duration)*next.k
	}
	d.input.Remaining = m4a.PacketReadLimit
	n, err := next.rd.ReadFrameInto(d.buf)
	if errors.Is(err, io.ErrShortBuffer) && n <= m4a.PacketReadLimit {
		d.buf = make([]byte, n)
		d.input.Remaining = m4a.PacketReadLimit
		n, err = next.rd.ReadFrameInto(d.buf)
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return media.Packet{}, wrapError(err)
	}
	d.read++
	p.Data = d.buf[:n]
	return p, nil
}

// SeekPacket implements media.PacketSeeker. It positions every track, the
// others at the same time as the chosen one.
func (d *demuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if stream < 0 || stream >= len(d.tracks) {
		return 0, fmt.Errorf("mp4: %w: stream %d", media.ErrUnsupported, stream)
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	t := d.tracks[stream]
	pts = max(pts, 0)
	if t.size > 0 {
		last := t.rd.Info().FrameCount - 1
		if last < 0 {
			return 0, nil
		}
		idx := int(min(pts/t.size, int64(last)))
		if err := t.rd.SeekSample(idx); err != nil {
			return 0, wrapError(err)
		}
		for _, o := range d.tracks {
			if o != t {
				d.seekOther(o, t, pts)
			}
		}
		return int64(idx) * t.size, nil
	}
	_, landed, err := t.rd.SeekTick(uint64(pts / t.k))
	if err != nil {
		return 0, wrapError(err)
	}
	for _, o := range d.tracks {
		if o != t {
			d.seekOther(o, t, pts)
		}
	}
	return landed * t.k, nil
}

// seekOther brings another track to the time of the chosen one. A track that
// cannot seek by time restarts, which only costs reading.
func (d *demuxer) seekOther(o, t *track, pts int64) {
	if _, _, err := o.rd.SeekTick(uint64(rescale(pts, o.scale/o.k, t.scale/t.k))); err != nil && o.rd.Info().FrameCount > 0 {
		_ = o.rd.SeekSample(0)
	}
}
