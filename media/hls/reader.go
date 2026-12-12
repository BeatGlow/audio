package hls

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Fetch returns the body at uri. uri is absolute, resolved against the
// playlist URI. A length of -1 asks for the whole body. Otherwise the caller
// wants length bytes starting at offset, as EXT-X-BYTERANGE says, for example
// with an HTTP Range header. The Fetch function owns networking, retries and
// credentials.
//
// Error text from this package never holds the userinfo, query or fragment
// of a URI, which can carry access tokens: the Reader removes them from the
// text of the errors Fetch returns, and errors.Is and errors.As still reach
// the original error.
type Fetch func(ctx context.Context, uri string, offset, length int64) (io.ReadCloser, error)

// Options configure a [Reader].
type Options struct {
	// Fetch loads playlists and segments. It is required.
	Fetch Fetch

	// Variant picks one variant of a multivariant playlist and returns its
	// index. Nil picks the highest BANDWIDTH variant whose CODECS lists only
	// audio, else the lowest BANDWIDTH variant. There is no switching.
	Variant func([]Variant) int

	// Now is a clock for tests. Nil means time.Now.
	Now func() time.Time

	// Sleep waits for d or until ctx ends and returns the context error in
	// that case. It is a hook for tests. Nil waits on a timer.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Variant is one entry of a multivariant playlist.
type Variant struct {
	URI       string
	Bandwidth int
	Codecs    []string
	Audio     string // GROUP-ID of the audio renditions
}

// Segment is one media segment.
type Segment struct {
	URI           string
	Sequence      int64         // media sequence number
	Duration      time.Duration // EXTINF
	Discontinuity bool          // EXT-X-DISCONTINUITY before this segment, or segments were skipped
	Title         string        // EXTINF title, often "now playing" on radio

	// Offset and Length are the byte range of the segment within the
	// resource. Length is -1 for the whole resource.
	Offset, Length int64

	// Body is the segment data. The caller closes it. Next closes the body
	// of the previous segment if the caller has not.
	Body io.ReadCloser
}

// Reader walks the media segments of a playlist. Serialize calls.
type Reader struct {
	fetch Fetch
	now   func() time.Time
	sleep func(context.Context, time.Duration) error

	uri string // media playlist URI

	pl        *playlist
	raw       []byte
	lastStart time.Time
	changed   bool // the last load differed from the one before

	started     bool
	next        int64 // sequence number of the next segment
	pendingDisc bool

	prev   *onceCloser
	closed bool
}

// NewReader loads the playlist at uri. For a multivariant playlist it picks
// one variant and loads its media playlist, or the media playlist of its
// audio rendition.
func NewReader(ctx context.Context, uri string, o Options) (*Reader, error) {
	if ctx == nil {
		return nil, errors.New("hls: nil context")
	}
	if o.Fetch == nil {
		return nil, errors.New("hls: Options.Fetch is required")
	}
	r := &Reader{fetch: o.Fetch, now: o.Now, sleep: o.Sleep}
	if r.now == nil {
		r.now = time.Now
	}
	if r.sleep == nil {
		r.sleep = sleepTimer
	}
	pl, raw, err := r.load(ctx, uri)
	if err != nil {
		return nil, err
	}
	if pl.master {
		mediaURI, err := chooseMedia(pl, o.Variant)
		if err != nil {
			return nil, err
		}
		uri = mediaURI
		if pl, raw, err = r.load(ctx, uri); err != nil {
			return nil, err
		}
		if pl.master {
			return nil, fmt.Errorf("%w: variant %s is a multivariant playlist", ErrPlaylist, redactURI(uri))
		}
	}
	r.uri, r.pl, r.raw, r.changed = uri, pl, raw, true
	return r, nil
}

// load fetches and parses the playlist at uri and notes when the load began.
func (r *Reader) load(ctx context.Context, uri string) (*playlist, []byte, error) {
	base, err := url.Parse(uri)
	if err != nil {
		return nil, nil, fmt.Errorf("hls: playlist URI %s: %s", redactURI(uri), uriError(err))
	}
	r.lastStart = r.now()
	rc, err := r.fetch(ctx, uri, 0, -1)
	if err != nil {
		return nil, nil, redactFetch("hls: fetch playlist", uri, err)
	}
	data, err := readPlaylist(rc)
	if err != nil {
		return nil, nil, redactFetch("hls: read playlist", uri, err)
	}
	pl, err := parsePlaylist(data, base)
	if err != nil {
		return nil, nil, err
	}
	return pl, data, nil
}

// chooseMedia returns the URI of the media playlist to follow.
func chooseMedia(pl *playlist, pick func([]Variant) int) (string, error) {
	if len(pl.variants) == 0 {
		return "", fmt.Errorf("%w: no variants", ErrPlaylist)
	}
	i := defaultVariant(pl.variants)
	if pick != nil {
		i = pick(append([]Variant(nil), pl.variants...))
		if i < 0 || i >= len(pl.variants) {
			return "", fmt.Errorf("hls: variant index %d out of range 0..%d", i, len(pl.variants)-1)
		}
	}
	v := pl.variants[i]
	if v.Audio == "" {
		return v.URI, nil
	}
	var first, def string
	for _, a := range pl.audioRenditions {
		if a.group != v.Audio || a.uri == "" {
			continue
		}
		if first == "" {
			first = a.uri
		}
		if a.def && def == "" {
			def = a.uri
		}
	}
	switch {
	case def != "":
		return def, nil
	case first != "":
		return first, nil
	}
	return v.URI, nil
}

// audioPrefixes are the CODECS entries that name audio only.
var audioPrefixes = []string{"mp4a.", "ac-3", "ec-3", "ac-4", "opus", "flac", "alac", "mp3"}

func audioOnly(v Variant) bool {
	if len(v.Codecs) == 0 {
		return false
	}
	for _, c := range v.Codecs {
		ok := false
		for _, p := range audioPrefixes {
			if strings.HasPrefix(strings.ToLower(c), p) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// defaultVariant picks the highest bandwidth audio-only variant, else the
// lowest bandwidth variant. The earlier of equal variants wins.
func defaultVariant(vs []Variant) int {
	best := -1
	for i, v := range vs {
		if audioOnly(v) && (best < 0 || v.Bandwidth > vs[best].Bandwidth) {
			best = i
		}
	}
	if best >= 0 {
		return best
	}
	best = 0
	for i, v := range vs {
		if v.Bandwidth < vs[best].Bandwidth {
			best = i
		}
	}
	return best
}

// targetDuration is the reload interval base. A playlist without the tag
// falls back to its longest segment.
func (p *playlist) targetDuration() time.Duration {
	if p.target > 0 {
		return p.target
	}
	var m time.Duration
	for _, s := range p.segments {
		m = max(m, s.duration)
	}
	return max(m, time.Second)
}

// startIndex is the index of the first segment to play. A live playlist
// starts no closer than three target durations to its end (section 6.3.3).
func (p *playlist) startIndex() int {
	if p.ended() || p.playlistType == "EVENT" {
		return 0
	}
	need := 3 * p.targetDuration()
	var sum time.Duration
	for i := len(p.segments) - 1; i >= 0; i-- {
		sum += p.segments[i].duration
		if sum >= need {
			return i
		}
	}
	return 0
}

// Next returns the next segment in order. On a live playlist it reloads the
// playlist, waiting one target duration after a changed load and half of it
// after an unchanged one (section 6.3.4), and blocks until a new segment
// appears or ctx ends. It returns io.EOF after EXT-X-ENDLIST. A segment that
// fails to fetch is tried again by the next call. When the playlist slid past
// segments that were not read, Next skips to the oldest available one and
// sets Discontinuity. A playlist whose end lies before the next segment, as
// after a server restart, restarts the sequence the same way.
func (r *Reader) Next(ctx context.Context) (*Segment, error) {
	if r.closed {
		return nil, fs.ErrClosed
	}
	r.closePrev()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s, disc, ok := r.pick(); ok {
			body, err := r.fetch(ctx, s.uri, s.offset, s.length)
			if err != nil {
				return nil, redactFetch(fmt.Sprintf("hls: fetch segment %d", s.seq), s.uri, err)
			}
			r.prev = &onceCloser{ReadCloser: body}
			r.next = s.seq + 1
			r.pendingDisc = false
			return &Segment{
				URI:           s.uri,
				Sequence:      s.seq,
				Duration:      s.duration,
				Discontinuity: disc,
				Title:         s.title,
				Offset:        s.offset,
				Length:        s.length,
				Body:          r.prev,
			}, nil
		}
		if r.pl.ended() {
			return nil, io.EOF
		}
		if err := r.reload(ctx); err != nil {
			return nil, err
		}
	}
}

// pick finds the next segment in the current playlist.
func (r *Reader) pick() (s segment, disc, ok bool) {
	p := r.pl
	first := p.mediaSeq
	end := first + int64(len(p.segments))
	switch {
	case !r.started:
		if len(p.segments) == 0 {
			return segment{}, false, false
		}
		r.started = true
		r.next = first + int64(p.startIndex())
	case r.next < first:
		r.next, r.pendingDisc = first, true
	case r.next > end:
		r.next, r.pendingDisc = first+int64(p.startIndex()), true
	}
	if r.next >= end {
		return segment{}, false, false
	}
	s = p.segments[r.next-first]
	return s, s.disc || r.pendingDisc, true
}

// reload waits until the next load is due and loads the playlist again.
func (r *Reader) reload(ctx context.Context) error {
	delay := r.pl.targetDuration()
	if !r.changed {
		delay /= 2
	}
	if d := r.lastStart.Add(delay).Sub(r.now()); d > 0 {
		if err := r.sleep(ctx, d); err != nil {
			return err
		}
	}
	pl, raw, err := r.load(ctx, r.uri)
	if err != nil {
		return err
	}
	if pl.master {
		return fmt.Errorf("%w: media playlist became a multivariant playlist", ErrPlaylist)
	}
	r.changed = !bytes.Equal(raw, r.raw)
	r.pl, r.raw = pl, raw
	return nil
}

func (r *Reader) closePrev() {
	if r.prev != nil {
		_ = r.prev.Close()
		r.prev = nil
	}
}

// Close closes the body of the last segment. It does not stop a Next that is
// waiting, which ends with its context.
func (r *Reader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	if r.prev == nil {
		return nil
	}
	err := r.prev.Close()
	r.prev = nil
	return err
}

// onceCloser makes Close idempotent, so the caller and Next may both close.
type onceCloser struct {
	io.ReadCloser
	once sync.Once
	err  error
}

func (c *onceCloser) Close() error {
	c.once.Do(func() { c.err = c.ReadCloser.Close() })
	return c.err
}

func sleepTimer(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
