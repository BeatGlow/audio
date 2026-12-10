package sid

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/songlengths"
)

// Name is the sequencer name.
const Name = "SID"

// maxFile bounds the bytes Load reads: a 64 KB program and a header.
const maxFile = 1 << 20

// probeSize is the number of leading bytes Probe inspects: the magic and the
// version.
const probeSize = 6

// ErrStereoWidth reports a [WithStereo] width outside 0 to 1.
var ErrStereoWidth = errors.New("sid: stereo width outside 0 to 1")

// Sequencer reads PSID and RSID tunes.
var Sequencer media.Sequencer = format{}

func init() { media.RegisterSequencer(Sequencer) }

// Model is a SID chip revision.
type Model uint8

// Chip models. ModelAuto takes the model from the tune header and falls back
// to the 6581 when the header does not say.
const (
	ModelAuto Model = iota
	Model6581
	Model8580
)

// String returns the part number, or "auto".
func (m Model) String() string {
	switch m {
	case Model6581:
		return "6581"
	case Model8580:
		return "8580"
	}
	return "auto"
}

// SongLengths is a subtune length database in the HVSC Songlengths format.
type SongLengths struct{ db *songlengths.DB }

// ParseSongLengths reads a Songlengths database, either the text form
// (Songlengths.md5) or its legacy form.
func ParseSongLengths(r io.Reader) (*SongLengths, error) {
	db, err := songlengths.Parse(r)
	if err != nil {
		return nil, err
	}
	return &SongLengths{db}, nil
}

// BuiltinSongLengths returns the database that ships with the package.
func BuiltinSongLengths() *SongLengths { return &SongLengths{songlengths.Builtin()} }

// Len returns the number of tunes in the database.
func (l *SongLengths) Len() int { return l.db.Len() }

type options struct {
	subtune    int
	lengths    *songlengths.DB
	lengthsSet bool
	model      Model
	duration   time.Duration
	width      float64
	widthSet   bool
	roms       *ROMs
}

// Option adjusts how [Load] reads a tune.
type Option func(*options)

// WithSubtune plays subtune n, counted from 1, instead of the start song of
// the header. A tune opened through the media package takes its subtune
// from media.WithTrack instead.
func WithSubtune(n int) Option { return func(o *options) { o.subtune = n } }

// WithSongLengths looks the tune up in db before the song length table of a
// version 5 file, and instead of the built-in database ([SongLengths]). A nil db disables the
// database lookup; the table of the file still counts.
func WithSongLengths(db *SongLengths) Option {
	return func(o *options) {
		o.lengths, o.lengthsSet = nil, true
		if db != nil {
			o.lengths = db.db
		}
	}
}

// WithModel forces the chip model of every SID of the tune.
func WithModel(m Model) Option { return func(o *options) { o.model = m } }

// WithDuration ends the stream after d, whatever the database says. A zero
// or negative d leaves the length to the database.
func WithDuration(d time.Duration) Option { return func(o *options) { o.duration = d } }

// WithStereo sets how far apart the chips of a tune with several SIDs are
// panned: 0 mixes every chip to both channels, as a mono signal, 1 is the
// full separation of the layout, which a version 5 header can choose, and
// values in between narrow it. Without this option the width is 0, the mono
// mix. A tune with one SID is not affected. Load fails with
// [ErrStereoWidth] for a width outside 0 to 1. See the package
// documentation for the layout and the pan law.
func WithStereo(width float64) Option {
	return func(o *options) { o.width, o.widthSet = width, true }
}

type format struct{}

func (format) Name() string         { return Name }
func (format) Extensions() []string { return []string{".sid", ".psid", ".rsid"} }

func (format) Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if size >= 0 && size < probeSize {
		return false, nil
	}
	head := make([]byte, probeSize)
	n, err := r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if n < probeSize || string(head[1:4]) != "SID" || head[0] != 'P' && head[0] != 'R' {
		return false, nil
	}
	version := int(head[4])<<8 | int(head[5])
	return version >= 1 && version <= 5, nil
}

func (format) Load(ctx context.Context, r io.Reader, o media.LoadOptions) (media.Module, error) {
	var opts []Option
	if o.TrackSelected {
		if o.Track < 1 {
			return nil, fmt.Errorf("sid: %w: %d", audio.ErrInvalidTrack, o.Track)
		}
		opts = append(opts, WithSubtune(o.Track))
	}
	m, err := load(ctx, r, opts)
	if err != nil {
		return nil, err
	}
	return m, nil
}

// Load reads a PSID or RSID tune from the beginning of r.
func Load(r io.Reader, opts ...Option) (*Module, error) {
	return load(context.Background(), r, opts)
}

func load(ctx context.Context, r io.Reader, opts []Option) (*Module, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	data, err := io.ReadAll(io.LimitReader(sequencer.NewContextReader(ctx, r), maxFile))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("sid: read: %w", err)
	}
	if o.widthSet && !(o.width >= 0 && o.width <= 1) {
		return nil, fmt.Errorf("%w: %v", ErrStereoWidth, o.width)
	}
	file, err := psid.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("sid: %w", err)
	}
	song := file.StartSong
	if o.subtune != 0 {
		song = o.subtune
	}
	if song < 1 || song > file.Songs {
		return nil, fmt.Errorf("sid: %w: subtune %d of %d", audio.ErrInvalidTrack, song, file.Songs)
	}
	roms, err := romsFor(file.RSID, o)
	if err != nil {
		return nil, err
	}
	m := &Module{file: file, song: song, model: o.model, stereo: defaultWidth, roms: roms}
	if o.widthSet {
		m.stereo = o.width
	}
	switch {
	case o.duration > 0:
		m.length = o.duration
	default:
		m.length = tuneLength(data, file, song, o)
	}
	return m, nil
}

// tuneLength returns the length of subtune song, or 0 when it is unknown: the
// entry of a database passed to WithSongLengths, else the length table of a
// version 5 file, else the entry of the built-in database.
func tuneLength(data []byte, file *psid.File, song int, o options) time.Duration {
	lookup := func(db *songlengths.DB) time.Duration {
		if db == nil {
			return 0
		}
		if lengths, ok := db.LookupFile(data); ok && song <= len(lengths) {
			return lengths[song-1]
		}
		return 0
	}
	if o.lengthsSet {
		if d := lookup(o.lengths); d > 0 {
			return d
		}
	}
	if song <= len(file.SongLengths) && file.SongLengths[song-1] > 0 {
		return file.SongLengths[song-1]
	}
	if o.lengthsSet {
		return 0
	}
	return lookup(songlengths.Builtin())
}
