package cdda

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	blockSectors = 8 // Sectors in a packet.
	slack        = 8 // Spare capacity after each packet, for codecs that load whole words.
)

// NewDemuxer implements media.DemuxContainer. in.Reader is the input
// handle: a Drive, an optical drive as an *os.File, or a CUE sheet. A CUE
// sheet finds its BIN files through o.OpenFile, or, when the handle is a
// file, in the directory of the sheet.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if in.Reader == nil {
		return nil, errorf("nil input")
	}
	tracks, closer, err := openTracks(ctx, in.Reader, o)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, errorf("%w", err)
	}
	d, err := newDemuxer(ctx, tracks, closer, o)
	if err != nil {
		if closer != nil {
			err = errors.Join(err, closer.Close())
		}
		return nil, errorf("%w", err)
	}
	return d, nil
}

// openTracks finds the audio tracks of the input and the closer of the
// files it opened.
func openTracks(ctx context.Context, handle io.Reader, o media.DemuxOptions) ([]Track, io.Closer, error) {
	if drive, ok := handle.(Drive); ok {
		tracks, err := drive.Tracks()
		return tracks, nil, err
	}
	file, isFile := handle.(*os.File)
	if isFile && isDevice(file) {
		tracks, err := NewDevice(file).Tracks()
		return tracks, nil, err
	}
	open := o.OpenFile
	if open == nil && isFile {
		root, err := os.OpenRoot(filepath.Dir(file.Name()))
		if err != nil {
			return nil, nil, err
		}
		open = func(name string) (io.ReadSeeker, error) { return root.Open(name) }
		tracks, closer, err := imageSheetTracks(ctx, handle, open)
		if err != nil {
			return nil, nil, errors.Join(err, root.Close())
		}
		return tracks, closerOf(closer, root), nil
	}
	if open == nil {
		return nil, nil, fmt.Errorf("%w: a CUE sheet needs a file system for its BIN files", media.ErrUnsupported)
	}
	return imageSheetTracks(ctx, handle, open)
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var err error
	for _, c := range m {
		err = errors.Join(err, c.Close())
	}
	return err
}

func closerOf(c ...io.Closer) io.Closer { return multiCloser(c) }

type part struct {
	track Track
	base  int64 // Frames before the track in the presentation.
}

func newDemuxer(ctx context.Context, tracks []Track, closer io.Closer, o media.DemuxOptions) (*demuxer, error) {
	if len(tracks) == 0 {
		return nil, fmt.Errorf("%w: %w", media.ErrUnsupported, errNoTracks)
	}
	count := len(tracks)
	if tracks[0].Number == 0 {
		count--
	}
	if o.TrackSelected {
		found := false
		for i, t := range tracks {
			if t.Number == o.Track {
				tracks, found = tracks[i:i+1], true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("%w: disc has no audio track %d", audio.ErrInvalidTrack, o.Track)
		}
	}
	d := &demuxer{ctx: ctx, closer: closer, limit: o.PacketLimit, buf: make([]byte, blockSectors*sectorBytes+slack)}
	var total int64
	for _, t := range tracks {
		if t.Sectors > (math.MaxInt64-total)/framesPerSector {
			return nil, fmt.Errorf("%w: CD presentation is too long", audio.ErrFormat)
		}
		d.parts = append(d.parts, part{track: t, base: total})
		total += t.Sectors * framesPerSector
	}
	d.total = total
	stream, match := media.Identify(Name, media.NativeStream{ID: nativeID, Format: stereo})
	if match != media.Matched {
		stream.Codec, stream.NativeID, stream.Format, stream.TimeBase = CodecPCM, nativeID, stereo, RateHz
	}
	stream.Format = stereo
	stream.Frames = total
	if o.Metadata != media.MetadataNone {
		stream.Metadata = metadata(count, o)
	}
	d.stream = stream
	return d, nil
}

// metadata holds the track count and the selected track.
func metadata(count int, o media.DemuxOptions) tag.Metadata {
	fields := []tag.SourceTag{{
		Namespace: "CDDA",
		Name:      "TRACKCOUNT",
		Values:    []string{strconv.Itoa(count)},
		Scope:     tag.ScopeAlbum,
		Key:       tag.TrackCount,
	}}
	if o.TrackSelected {
		fields = append(fields, tag.SourceTag{
			Namespace: "CDDA",
			Name:      "TRACKNUMBER",
			Values:    []string{strconv.Itoa(o.Track)},
			Scope:     tag.ScopeTrack,
			Key:       tag.TrackNumber,
		})
	}
	return tag.NewMetadata(fields, nil)
}

type demuxer struct {
	ctx    context.Context
	stream media.Stream
	closer io.Closer
	parts  []part
	total  int64
	limit  int

	cur      int   // Index of the current part.
	sector   int64 // Sector within it.
	packets  int
	buf      []byte
	terminal error
	closed   bool
}

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return []media.Stream{d.stream} }

func (d *demuxer) Metadata() tag.Metadata { return d.stream.Metadata }

func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	if d.closed {
		return nil
	}
	d.closed = true
	if d.closer != nil {
		return d.closer.Close()
	}
	return nil
}

// ReadPacket returns up to eight sectors of the current track.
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
	if d.cur == len(d.parts) {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.packets >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	part := d.parts[d.cur]
	n := min(blockSectors, part.track.Sectors-d.sector)
	data := d.buf[:int(n)*sectorBytes]
	if err := part.track.Read(data, part.track.Start+d.sector); err != nil {
		return media.Packet{}, errorf("track %d, sector %d: %w", part.track.Number, d.sector, err)
	}
	p := media.Packet{
		Data:     data[:len(data):len(d.buf)],
		PTS:      part.base + d.sector*framesPerSector,
		Duration: n * framesPerSector,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	d.sector += n
	if d.sector == part.track.Sectors {
		d.cur, d.sector = d.cur+1, 0
	}
	d.packets++
	return p, nil
}

// SeekPacket positions the next packet at the sector that holds frame pts,
// and returns the first frame of that sector.
func (d *demuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if stream != 0 || pts < 0 || pts > d.total {
		return 0, errorf("%w: invalid seek to frame %d of %d in stream %d", media.ErrUnsupported, pts, d.total, stream)
	}
	d.terminal = nil
	for i, p := range d.parts {
		if length := p.track.Sectors * framesPerSector; pts < p.base+length {
			d.cur, d.sector = i, (pts-p.base)/framesPerSector
			return p.base + d.sector*framesPerSector, nil
		}
	}
	d.cur, d.sector = len(d.parts), 0
	return d.total, nil
}
