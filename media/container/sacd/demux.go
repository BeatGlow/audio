package sacd

import (
	"context"
	"errors"
	"io"
	"strconv"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const frameSamples = dsd.SACDFrameSamples

// NewDemuxer implements media.DemuxContainer. The input must allow random
// access.
func (c Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !in.RandomAccess() {
		return nil, errorf("%w", media.ErrSeekRequired)
	}
	disc, err := dsd.OpenSACDDisc(in.At, in.Size)
	if err != nil {
		return nil, errorf("%w", err)
	}
	all, err := disc.Areas()
	if err != nil {
		return nil, errorf("%w", err)
	}
	chosen := c.choose(all)
	if len(chosen) == 0 {
		return nil, errorf("%w: requested SACD audio area unavailable", media.ErrUnsupported)
	}
	d := &demuxer{ctx: ctx, limit: o.PacketLimit}
	for _, info := range chosen {
		a, err := newArea(ctx, disc, info, o)
		if err != nil {
			return nil, errorf("%w", err)
		}
		d.areas = append(d.areas, a)
		d.streams = append(d.streams, a.stream)
	}
	return d, nil
}

// choose picks the areas the container opens.
func (c Container) choose(all []dsd.SACDArea) []dsd.SACDArea {
	var out []dsd.SACDArea
	for _, a := range all {
		switch c.Areas {
		case Stereo:
			if !a.Multichannel {
				out = append(out, a)
			}
		case Multichannel:
			if a.Multichannel {
				out = append(out, a)
			}
		case Both:
			out = append(out, a)
		}
	}
	if c.Areas == Preferred && len(all) > 0 {
		out = all[:1]
	}
	return out
}

// area is one stream: a range of frames of an audio area.
type area struct {
	stream     media.Stream
	info       dsd.SACDArea
	reader     *dsd.SACDFrameReader
	start, end uint64 // Frames of the area.
	next       uint64 // Next frame to read, from start.
}

func newArea(ctx context.Context, disc *dsd.SACDDisc, info dsd.SACDArea, o media.DemuxOptions) (*area, error) {
	start, end := uint64(0), info.Frames
	if o.TrackSelected {
		var err error
		if start, end, err = trackRange(info, o.Track); err != nil {
			return nil, err
		}
	}
	layout := audio.LayoutFromMask(info.Channels, 0)
	codec, native := CodecDSD, "DSD"
	if info.DST {
		codec, native = CodecDST, "DST"
	}
	stream, match := media.Identify(Name, media.NativeStream{ID: native, Format: audio.Format{Layout: layout}})
	if match != media.Matched {
		stream.Codec, stream.NativeID = codec, native
	}
	samples := int64(end-start) * frameSamples
	stream.TimeBase = dsd.SACDRate
	stream.Frames = samples
	stream.DSD = &media.DSDFormat{RateHz: dsd.SACDRate, Layout: layout, SampleCount: samples}
	if o.Metadata != media.MetadataNone {
		stream.Metadata = trackMetadata(len(info.TrackStarts), o)
	}
	return &area{
		stream: stream, info: info,
		reader: disc.NewFrameReader(ctx, info, start, end),
		start:  start, end: end, next: start,
	}, nil
}

// trackRange returns the frames of a track, or of the audio before the first
// track for track 0.
func trackRange(a dsd.SACDArea, number int) (start, end uint64, err error) {
	if number == 0 {
		if len(a.TrackStarts) == 0 || a.TrackStarts[0] == 0 {
			return 0, 0, errors.Join(audio.ErrInvalidTrack, errors.New("SACD area has no first pregap"))
		}
		return 0, a.TrackStarts[0], nil
	}
	if number < 0 || number > len(a.TrackStarts) {
		return 0, 0, errorFor(number, "no SACD track")
	}
	start, length := a.TrackStarts[number-1], a.TrackFrames[number-1]
	if length == 0 || start > a.Frames || length > a.Frames-start {
		return 0, 0, errorFor(number, "SACD track has no playable extent")
	}
	return start, start + length, nil
}

func errorFor(number int, what string) error {
	return errors.Join(audio.ErrInvalidTrack, errors.New(what+" "+strconv.Itoa(number)))
}

// trackMetadata holds the track count and the selected track.
func trackMetadata(count int, o media.DemuxOptions) tag.Metadata {
	fields := []tag.SourceTag{{
		Namespace: "SACD",
		Name:      "TRACKCOUNT",
		Values:    []string{strconv.Itoa(count)},
		Scope:     tag.ScopeAlbum,
		Key:       tag.TrackCount,
	}}
	if o.TrackSelected {
		fields = append(fields, tag.SourceTag{
			Namespace: "SACD",
			Name:      "TRACKNUMBER",
			Values:    []string{strconv.Itoa(o.Track)},
			Scope:     tag.ScopeTrack,
			Key:       tag.TrackNumber,
		})
	}
	return tag.NewMetadata(fields, nil)
}

type demuxer struct {
	ctx      context.Context
	streams  []media.Stream
	areas    []*area
	limit    int
	packets  int
	terminal error
	closed   bool
}

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata describes the first stream.
func (d *demuxer) Metadata() tag.Metadata { return d.streams[0].Metadata }

func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// ReadPacket returns the next frame, taking the area that is furthest behind
// when the demuxer has several.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return media.Packet{}, d.terminal
	}
	p, err := d.read()
	if err != nil {
		d.terminal = err
	}
	return p, err
}

func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	index := -1
	for i, a := range d.areas {
		if a.next < a.end && (index < 0 || a.next-a.start < d.areas[index].next-d.areas[index].start) {
			index = i
		}
	}
	if index < 0 {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.packets >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	a := d.areas[index]
	frame, err := a.reader.Next()
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return media.Packet{}, errorf("%w", err)
	}
	data := frame.Data
	if a.stream.Codec == CodecDSD {
		data = frame.DSD(a.info.Channels)
	}
	p := media.Packet{
		Stream:   index,
		Data:     data,
		PTS:      int64(a.next-a.start) * frameSamples,
		Duration: frameSamples,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	a.next++
	d.packets++
	return p, nil
}

// SeekPacket positions every stream at the frame that holds pts, so that
// the streams of a disc stay together. It returns the start of that frame.
func (d *demuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if stream < 0 || stream >= len(d.areas) || pts < 0 {
		return 0, errorf("%w: invalid seek to %d in stream %d", media.ErrUnsupported, pts, stream)
	}
	frame := uint64(pts / frameSamples)
	if length := d.areas[stream].end - d.areas[stream].start; frame > length {
		return 0, errorf("%w: seek to frame %d of %d", media.ErrUnsupported, frame, length)
	}
	for _, a := range d.areas {
		target := min(a.start+frame, a.end)
		if err := a.reader.Seek(target); err != nil {
			return 0, errorf("%w", err)
		}
		a.next = target
	}
	d.terminal = nil
	return int64(frame) * frameSamples, nil
}
