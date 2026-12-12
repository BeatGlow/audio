package hls

import (
	"bytes"
	"errors"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media"
)

// The playlists below are the examples of RFC 8216 section 8, as the RFC
// prints them. Section 8.6 prints each EXT-X-MEDIA tag over several lines
// joined by a backslash, which means "the tag continues on the next line with
// whitespace removed", so they are joined here. Section 8.6 also condenses
// the CODECS values to "...".
const (
	rfcSimple = `#EXTM3U
#EXT-X-TARGETDURATION:10
#EXT-X-VERSION:3
#EXTINF:9.009,
http://media.example.com/first.ts
#EXTINF:9.009,
http://media.example.com/second.ts
#EXTINF:3.003,
http://media.example.com/third.ts
#EXT-X-ENDLIST
`

	rfcLive = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:8
#EXT-X-MEDIA-SEQUENCE:2680

#EXTINF:7.975,
https://priv.example.com/fileSequence2680.ts
#EXTINF:7.941,
https://priv.example.com/fileSequence2681.ts
#EXTINF:7.975,
https://priv.example.com/fileSequence2682.ts
`

	rfcEncrypted = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-MEDIA-SEQUENCE:7794
#EXT-X-TARGETDURATION:15

#EXT-X-KEY:METHOD=AES-128,URI="https://priv.example.com/key.php?r=52"

#EXTINF:2.833,
http://media.example.com/fileSequence52-A.ts
`

	rfcMaster = `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=1280000,AVERAGE-BANDWIDTH=1000000
http://example.com/low.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2560000,AVERAGE-BANDWIDTH=2000000
http://example.com/mid.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=7680000,AVERAGE-BANDWIDTH=6000000
http://example.com/hi.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=65000,CODECS="mp4a.40.5"
http://example.com/audio-only.m3u8
`

	rfcAudio = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="English",DEFAULT=YES,AUTOSELECT=YES,LANGUAGE="en",URI="main/english-audio.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="Deutsch",DEFAULT=NO,AUTOSELECT=YES,LANGUAGE="de",URI="main/german-audio.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="Commentary",DEFAULT=NO,AUTOSELECT=NO,LANGUAGE="en",URI="commentary/audio-only.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=1280000,CODECS="...",AUDIO="aac"
low/video-only.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2560000,CODECS="...",AUDIO="aac"
mid/video-only.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=7680000,CODECS="...",AUDIO="aac"
hi/video-only.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=65000,CODECS="mp4a.40.5",AUDIO="aac"
main/english-audio.m3u8
`
)

func mustParse(t *testing.T, text, base string) *playlist {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	p, err := parsePlaylist([]byte(text), u)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestRFC8216Examples parses the playlists of RFC 8216 sections 8.1, 8.2,
// 8.4 and 8.6.
func TestRFC8216Examples(t *testing.T) {
	t.Run("8.1 simple", func(t *testing.T) {
		p := mustParse(t, rfcSimple, "http://media.example.com/list.m3u8")
		if p.master || !p.endList || p.version != 3 || p.target != 10*time.Second || p.mediaSeq != 0 {
			t.Fatalf("header: %+v", p)
		}
		want := []segment{
			{uri: "http://media.example.com/first.ts", seq: 0, duration: 9009 * time.Millisecond, length: -1},
			{uri: "http://media.example.com/second.ts", seq: 1, duration: 9009 * time.Millisecond, length: -1},
			{uri: "http://media.example.com/third.ts", seq: 2, duration: 3003 * time.Millisecond, length: -1},
		}
		if !reflect.DeepEqual(p.segments, want) {
			t.Fatalf("segments:\n%+v\nwant\n%+v", p.segments, want)
		}
	})
	t.Run("8.2 live", func(t *testing.T) {
		p := mustParse(t, rfcLive, "https://priv.example.com/live.m3u8")
		if p.endList || p.ended() || p.target != 8*time.Second || p.mediaSeq != 2680 || len(p.segments) != 3 {
			t.Fatalf("playlist: %+v", p)
		}
		if s := p.segments[2]; s.seq != 2682 || s.duration != 7975*time.Millisecond ||
			s.uri != "https://priv.example.com/fileSequence2682.ts" {
			t.Fatalf("last segment: %+v", s)
		}
		// Three target durations are 24 s and the playlist holds 23.891 s,
		// so playback starts at the first segment.
		if i := p.startIndex(); i != 0 {
			t.Fatalf("start index %d", i)
		}
	})
	t.Run("8.4 master", func(t *testing.T) {
		p := mustParse(t, rfcMaster, "http://example.com/master.m3u8")
		if !p.master || len(p.variants) != 4 {
			t.Fatalf("playlist: %+v", p)
		}
		want := Variant{URI: "http://example.com/audio-only.m3u8", Bandwidth: 65000, Codecs: []string{"mp4a.40.5"}}
		if !reflect.DeepEqual(p.variants[3], want) {
			t.Fatalf("variant 3: %+v", p.variants[3])
		}
		if p.variants[0].Bandwidth != 1280000 || p.variants[2].URI != "http://example.com/hi.m3u8" {
			t.Fatalf("variants: %+v", p.variants)
		}
	})
	t.Run("8.6 audio renditions", func(t *testing.T) {
		p := mustParse(t, rfcAudio, "http://example.com/master.m3u8")
		if len(p.audioRenditions) != 3 || len(p.variants) != 4 {
			t.Fatalf("playlist: %+v", p)
		}
		r := p.audioRenditions[0]
		if r.group != "aac" || r.name != "English" || !r.def || r.uri != "http://example.com/main/english-audio.m3u8" {
			t.Fatalf("rendition: %+v", r)
		}
		if p.audioRenditions[1].def {
			t.Fatal("second rendition is a default")
		}
		if v := p.variants[3]; v.Audio != "aac" || v.URI != "http://example.com/main/english-audio.m3u8" {
			t.Fatalf("variant: %+v", v)
		}
	})
}

func TestAttributeLists(t *testing.T) {
	a, err := parseAttrs(`BANDWIDTH=65000,CODECS="mp4a.40.2,avc1.4d401e",IV=0x00FF01,NAME="a=b", X-UNKNOWN=1.5`)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := a.integer("BANDWIDTH"); !ok || n != 65000 {
		t.Fatalf("BANDWIDTH: %d %v", n, ok)
	}
	if a.str("CODECS") != "mp4a.40.2,avc1.4d401e" || a.str("NAME") != "a=b" {
		t.Fatalf("quoted: %q %q", a.str("CODECS"), a.str("NAME"))
	}
	if b, ok := a.hex("IV"); !ok || !bytes.Equal(b, []byte{0x00, 0xff, 0x01}) {
		t.Fatalf("IV: %x %v", b, ok)
	}
	if _, ok := a.hex("BANDWIDTH"); ok {
		t.Fatal("decimal read as hex")
	}
	if _, ok := a.integer("CODECS"); ok {
		t.Fatal("quoted string read as integer")
	}
	for _, bad := range []string{`A`, `A="x`, `A="x"y`, `=1`} {
		if _, err := parseAttrs(bad); !errors.Is(err, ErrPlaylist) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestParseTags(t *testing.T) {
	const text = "\xef\xbb\xbf#EXTM3U\r\n" +
		"#EXT-X-VERSION:4\r\n#EXT-X-TARGETDURATION:6\r\n#EXT-X-MEDIA-SEQUENCE:100\r\n" +
		"#EXT-X-DISCONTINUITY-SEQUENCE:7\r\n#EXT-X-PLAYLIST-TYPE:EVENT\r\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2020-01-01T00:00:00Z\r\n#EXT-X-FUTURE-TAG:whatever=1\r\n" +
		"#EXTINF:6.000,Artist - Title\r\nseg100.aac\r\n" +
		"#EXT-X-DISCONTINUITY\r\n#EXTINF:5.5,\r\nseg101.aac\r\n" +
		"#EXT-X-KEY:METHOD=NONE\r\n#EXTINF:6,\r\nseg102.aac\r\n"
	p := mustParse(t, text, "http://h.example/a/b.m3u8")
	if p.discSeq != 7 || p.playlistType != "EVENT" || p.mediaSeq != 100 || p.version != 4 || len(p.segments) != 3 {
		t.Fatalf("playlist: %+v", p)
	}
	if s := p.segments[0]; s.title != "Artist - Title" || s.disc || s.uri != "http://h.example/a/seg100.aac" {
		t.Fatalf("segment 0: %+v", s)
	}
	if s := p.segments[1]; !s.disc || s.duration != 5500*time.Millisecond || s.seq != 101 {
		t.Fatalf("segment 1: %+v", s)
	}
	if p.segments[2].disc || p.segments[2].duration != 6*time.Second {
		t.Fatalf("segment 2: %+v", p.segments[2])
	}
	if p.startIndex() != 0 {
		t.Fatal("an EVENT playlist must start at the first segment")
	}
}

func TestParseErrors(t *testing.T) {
	for name, text := range map[string]string{
		"no header":      "#EXTINF:1,\nx.ts\n",
		"empty":          "",
		"bad extinf":     "#EXTM3U\n#EXTINF:abc,\nx.ts\n",
		"bad target":     "#EXTM3U\n#EXT-X-TARGETDURATION:x\n",
		"bad range":      "#EXTM3U\n#EXT-X-BYTERANGE:x\n",
		"range no start": "#EXTM3U\n#EXTINF:1,\n#EXT-X-BYTERANGE:10\nx.ts\n",
		"bad stream inf": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH\nx.m3u8\n",
		"mixed":          "#EXTM3U\n#EXTINF:1,\nx.ts\n#EXT-X-STREAM-INF:BANDWIDTH=1\ny.m3u8\n",
	} {
		if _, err := parsePlaylist([]byte(text), nil); !errors.Is(err, ErrPlaylist) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseUnsupported(t *testing.T) {
	for name, text := range map[string]string{
		"AES-128":    rfcEncrypted,
		"SAMPLE-AES": "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"k\"\n#EXTINF:1,\nx.ts\n",
		"fMP4 map":   "#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:1,\nx.m4s\n",
	} {
		if _, err := parsePlaylist([]byte(text), nil); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseByteRange(t *testing.T) {
	const text = `#EXTM3U
#EXT-X-VERSION:4
#EXT-X-TARGETDURATION:10
#EXTINF:10,
#EXT-X-BYTERANGE:1000@0
all.aac
#EXTINF:10,
#EXT-X-BYTERANGE:500
all.aac
#EXTINF:10,
#EXT-X-BYTERANGE:200@5000
all.aac
#EXTINF:10,
whole.aac
#EXT-X-ENDLIST
`
	p := mustParse(t, text, "http://x.example/p.m3u8")
	want := [][2]int64{{0, 1000}, {1000, 500}, {5000, 200}, {0, -1}}
	for i, s := range p.segments {
		if s.offset != want[i][0] || s.length != want[i][1] {
			t.Errorf("segment %d: offset %d length %d, want %v", i, s.offset, s.length, want[i])
		}
	}
}

func TestRelativeURIs(t *testing.T) {
	const text = `#EXTM3U
#EXT-X-TARGETDURATION:4
#EXTINF:4,
a.ts?token=1
#EXTINF:4,
../b/c.ts
#EXTINF:4,
/root.ts
#EXTINF:4,
//cdn.example.net/d.ts
#EXTINF:4,
https://other.example/e.ts
#EXT-X-ENDLIST
`
	p := mustParse(t, text, "https://radio.example/live/x/index.m3u8?sid=9")
	want := []string{
		"https://radio.example/live/x/a.ts?token=1",
		"https://radio.example/live/b/c.ts",
		"https://radio.example/root.ts",
		"https://cdn.example.net/d.ts",
		"https://other.example/e.ts",
	}
	for i, s := range p.segments {
		if s.uri != want[i] {
			t.Errorf("segment %d: %s, want %s", i, s.uri, want[i])
		}
	}
}

func FuzzParsePlaylist(f *testing.F) {
	for _, s := range []string{rfcSimple, rfcLive, rfcEncrypted, rfcMaster, rfcAudio,
		"#EXTM3U\n#EXT-X-BYTERANGE:5@1\n#EXTINF:1,t\nx\n",
		"#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",URI=\"u\"\n",
		"\xef\xbb\xbf#EXTM3U\r\n#EXT-X-MAP:URI=\"i\"\r\n"} {
		f.Add([]byte(s))
	}
	base, _ := url.Parse("http://fuzz.example/a/b.m3u8")
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := parsePlaylist(data, base)
		if err != nil {
			return
		}
		for i, s := range p.segments {
			if s.seq != p.mediaSeq+int64(i) || s.duration < 0 || s.length < -1 || s.offset < 0 {
				t.Fatalf("segment %d: %+v", i, s)
			}
		}
		p.startIndex()
		_ = defaultVariant(p.variants[:min(1, len(p.variants))])
		if len(p.variants) > 0 {
			_ = defaultVariant(p.variants)
		}
	})
}
