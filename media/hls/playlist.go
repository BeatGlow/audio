package hls

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BeatGlow/audio/media"
)

// ErrPlaylist reports a playlist that is not valid RFC 8216 syntax.
var ErrPlaylist = errors.New("hls: invalid playlist")

// maxPlaylist bounds the size of a playlist the reader accepts.
const maxPlaylist = 8 << 20

// attrs is an attribute list as section 4.2 defines it.
type attrs map[string]attrValue

type attrValue struct {
	s      string
	quoted bool
}

// parseAttrs parses NAME=VALUE pairs separated by commas. A value is a
// decimal or hexadecimal number, an enumerated string or a quoted string,
// which may hold commas.
func parseAttrs(s string) (attrs, error) {
	out := attrs{}
	for s = strings.TrimLeft(s, " \t"); s != ""; {
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("%w: attribute without a name", ErrPlaylist)
		}
		name := strings.TrimSpace(s[:eq])
		s = s[eq+1:]
		var v attrValue
		if strings.HasPrefix(s, `"`) {
			end := strings.IndexByte(s[1:], '"')
			if end < 0 {
				return nil, fmt.Errorf("%w: unterminated quoted string", ErrPlaylist)
			}
			v = attrValue{s: s[1 : 1+end], quoted: true}
			s = s[end+2:]
		} else {
			end := strings.IndexByte(s, ',')
			if end < 0 {
				end = len(s)
			}
			v = attrValue{s: strings.TrimSpace(s[:end])}
			s = s[end:]
		}
		s = strings.TrimLeft(s, " \t")
		if s != "" {
			if s[0] != ',' {
				return nil, fmt.Errorf("%w: junk after attribute %s", ErrPlaylist, name)
			}
			s = strings.TrimLeft(s[1:], " \t")
		}
		out[name] = v
	}
	return out, nil
}

func (a attrs) str(name string) string { return a[name].s }

func (a attrs) integer(name string) (int64, bool) {
	v, ok := a[name]
	if !ok || v.quoted {
		return 0, false
	}
	n, err := strconv.ParseInt(v.s, 10, 64)
	return n, err == nil
}

// hex decodes a hexadecimal sequence, which starts with 0x or 0X.
func (a attrs) hex(name string) ([]byte, bool) {
	v, ok := a[name]
	if !ok || v.quoted || len(v.s) < 3 || v.s[0] != '0' || (v.s[1] != 'x' && v.s[1] != 'X') {
		return nil, false
	}
	digits := v.s[2:]
	if len(digits)%2 == 1 {
		digits = "0" + digits
	}
	b, err := hex.DecodeString(digits)
	return b, err == nil
}

type rendition struct {
	group string
	name  string
	uri   string // absolute, or empty
	def   bool
}

type segment struct {
	uri      string // absolute
	seq      int64
	duration time.Duration
	title    string
	disc     bool
	offset   int64
	length   int64 // -1: whole resource
}

// playlist is a parsed media or multivariant playlist.
type playlist struct {
	master          bool
	version         int
	target          time.Duration
	mediaSeq        int64
	discSeq         int64
	endList         bool
	playlistType    string
	segments        []segment
	variants        []Variant
	audioRenditions []rendition
}

// ended reports that the playlist will not change any more.
func (p *playlist) ended() bool { return p.endList || p.playlistType == "VOD" }

// parsePlaylist parses a playlist read from data. base resolves relative
// URIs.
func parsePlaylist(data []byte, base *url.URL) (*playlist, error) {
	p := &playlist{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), maxPlaylist)
	first := true
	var (
		haveInf   bool
		inf       time.Duration
		title     string
		disc      bool
		haveRange bool
		rOff      int64
		rLen      int64
		prevEnd   int64 = -1
		stream    attrs
	)
	resolve := func(ref string) (string, error) {
		u, err := url.Parse(ref)
		if err != nil {
			return "", fmt.Errorf("%w: URI %s: %s", ErrPlaylist, redactURI(ref), uriError(err))
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		return u.String(), nil
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf")
			if line != "#EXTM3U" {
				return nil, fmt.Errorf("%w: missing #EXTM3U", ErrPlaylist)
			}
			first = false
			continue
		}
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			uri, err := resolve(line)
			if err != nil {
				return nil, err
			}
			switch {
			case stream != nil:
				v := Variant{URI: uri, Audio: stream.str("AUDIO")}
				if bw, ok := stream.integer("BANDWIDTH"); ok {
					v.Bandwidth = int(bw)
				}
				if c := stream.str("CODECS"); c != "" {
					for f := range strings.SplitSeq(c, ",") {
						if f = strings.TrimSpace(f); f != "" {
							v.Codecs = append(v.Codecs, f)
						}
					}
				}
				p.variants = append(p.variants, v)
				stream = nil
			case haveInf:
				s := segment{
					uri:      uri,
					seq:      p.mediaSeq + int64(len(p.segments)),
					duration: inf,
					title:    title,
					disc:     disc,
					length:   -1,
				}
				if haveRange {
					s.offset, s.length = rOff, rLen
					prevEnd = rOff + rLen
				} else {
					prevEnd = -1
				}
				p.segments = append(p.segments, s)
				haveInf, disc, haveRange, title = false, false, false, ""
			}
			continue
		}
		name, val, _ := strings.Cut(line, ":")
		switch name {
		case "#EXT-X-VERSION":
			n, err := strconv.Atoi(val)
			if err != nil {
				return nil, fmt.Errorf("%w: EXT-X-VERSION %q", ErrPlaylist, val)
			}
			p.version = n
		case "#EXT-X-TARGETDURATION":
			n, err := strconv.ParseInt(val, 10, 32)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%w: EXT-X-TARGETDURATION %q", ErrPlaylist, val)
			}
			p.target = time.Duration(n) * time.Second
		case "#EXT-X-MEDIA-SEQUENCE":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%w: EXT-X-MEDIA-SEQUENCE %q", ErrPlaylist, val)
			}
			if len(p.segments) == 0 {
				p.mediaSeq = n
			}
		case "#EXT-X-DISCONTINUITY-SEQUENCE":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%w: EXT-X-DISCONTINUITY-SEQUENCE %q", ErrPlaylist, val)
			}
			p.discSeq = n
		case "#EXT-X-ENDLIST":
			p.endList = true
		case "#EXT-X-PLAYLIST-TYPE":
			p.playlistType = strings.TrimSpace(val)
		case "#EXTINF":
			d, t, _ := strings.Cut(val, ",")
			secs, err := strconv.ParseFloat(strings.TrimSpace(d), 64)
			if err != nil || secs < 0 || secs > 1e6 {
				return nil, fmt.Errorf("%w: EXTINF %q", ErrPlaylist, val)
			}
			inf = time.Duration(secs * float64(time.Second))
			title = strings.TrimSpace(t)
			haveInf = true
		case "#EXT-X-DISCONTINUITY":
			disc = true
		case "#EXT-X-BYTERANGE":
			ln, off, hasOff := strings.Cut(strings.TrimSpace(val), "@")
			n, err := strconv.ParseInt(ln, 10, 64)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%w: EXT-X-BYTERANGE %q", ErrPlaylist, val)
			}
			rLen = n
			if hasOff {
				o, err := strconv.ParseInt(off, 10, 64)
				if err != nil || o < 0 {
					return nil, fmt.Errorf("%w: EXT-X-BYTERANGE %q", ErrPlaylist, val)
				}
				rOff = o
			} else {
				if prevEnd < 0 {
					return nil, fmt.Errorf("%w: EXT-X-BYTERANGE %q without offset after a whole segment", ErrPlaylist, val)
				}
				rOff = prevEnd
			}
			haveRange = true
		case "#EXT-X-KEY":
			a, err := parseAttrs(val)
			if err != nil {
				return nil, err
			}
			if m := a.str("METHOD"); m != "NONE" {
				return nil, fmt.Errorf("hls: EXT-X-KEY METHOD=%s: encrypted segments: %w", m, media.ErrUnsupported)
			}
		case "#EXT-X-MAP":
			return nil, fmt.Errorf("hls: EXT-X-MAP: fragmented MP4 segments: %w", media.ErrUnsupported)
		case "#EXT-X-STREAM-INF":
			a, err := parseAttrs(val)
			if err != nil {
				return nil, err
			}
			p.master = true
			stream = a
		case "#EXT-X-MEDIA":
			a, err := parseAttrs(val)
			if err != nil {
				return nil, err
			}
			if a.str("TYPE") != "AUDIO" {
				break
			}
			r := rendition{group: a.str("GROUP-ID"), name: a.str("NAME"), def: a.str("DEFAULT") == "YES"}
			if u := a.str("URI"); u != "" {
				if r.uri, err = resolve(u); err != nil {
					return nil, err
				}
			}
			p.audioRenditions = append(p.audioRenditions, r)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPlaylist, err)
	}
	if first {
		return nil, fmt.Errorf("%w: empty", ErrPlaylist)
	}
	if p.master && len(p.segments) > 0 {
		return nil, fmt.Errorf("%w: master and media playlist tags mixed", ErrPlaylist)
	}
	return p, nil
}

// readPlaylist reads a playlist body in full, up to maxPlaylist bytes.
func readPlaylist(rc io.ReadCloser) ([]byte, error) {
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxPlaylist+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPlaylist {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrPlaylist, maxPlaylist)
	}
	return data, nil
}
