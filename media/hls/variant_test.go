package hls

import (
	"reflect"
	"testing"
)

const mediaStub = "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg.aac\n#EXT-X-ENDLIST\n"

func openMaster(t *testing.T, master string, pick func([]Variant) int) (*Reader, []string) {
	t.Helper()
	n := newNet()
	n.put("http://example.com/dir/master.m3u8", master)
	for _, u := range []string{
		"http://example.com/low.m3u8", "http://example.com/mid.m3u8", "http://example.com/hi.m3u8",
		"http://example.com/audio-only.m3u8", "http://example.com/dir/low/video-only.m3u8",
		"http://example.com/dir/main/english-audio.m3u8", "http://example.com/dir/main/german-audio.m3u8",
		"http://example.com/dir/commentary/audio-only.m3u8", "http://example.com/dir/mid/video-only.m3u8",
		"http://example.com/dir/hi/video-only.m3u8", "http://example.com/dir/mid.m3u8",
	} {
		n.put(u, mediaStub)
	}
	o := newClock().opts(n)
	o.Variant = pick
	r, err := NewReader(t.Context(), "http://example.com/dir/master.m3u8", o)
	if err != nil {
		t.Fatal(err)
	}
	var uris []string
	for _, c := range n.log {
		uris = append(uris, c.URI)
	}
	return r, uris
}

func lastLoaded(t *testing.T, uris []string) string {
	t.Helper()
	if len(uris) != 2 {
		t.Fatalf("loads %v, want master and one media playlist", uris)
	}
	return uris[1]
}

func TestVariantChoice(t *testing.T) {
	t.Run("default prefers audio only", func(t *testing.T) {
		// 8.4: only the 65000 variant lists audio-only CODECS, though it
		// has the lowest bandwidth and the others have none.
		_, uris := openMaster(t, rfcMaster, nil)
		if got := lastLoaded(t, uris); got != "http://example.com/audio-only.m3u8" {
			t.Fatal(got)
		}
	})
	t.Run("default is the highest audio only", func(t *testing.T) {
		m := "#EXTM3U\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=64000,CODECS=\"mp4a.40.2\"\nlow.m3u8\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=128000,CODECS=\"mp4a.40.2\"\nmid.m3u8\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=900000,CODECS=\"avc1.4d401f,mp4a.40.2\"\nhi.m3u8\n"
		_, uris := openMaster(t, m, nil)
		if got := lastLoaded(t, uris); got != "http://example.com/dir/mid.m3u8" {
			// Relative to the master at /dir/, so the URI is /dir/mid.m3u8.
			t.Fatal(got)
		}
	})
	t.Run("lowest bandwidth without audio only", func(t *testing.T) {
		m := "#EXTM3U\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=2560000\n../mid.m3u8\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=1280000\n../low.m3u8\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=7680000,CODECS=\"avc1.4d401f,mp4a.40.2\"\n../hi.m3u8\n"
		_, uris := openMaster(t, m, nil)
		if got := lastLoaded(t, uris); got != "http://example.com/low.m3u8" {
			t.Fatal(got)
		}
	})
	t.Run("caller picks", func(t *testing.T) {
		var seen []Variant
		_, uris := openMaster(t, rfcMaster, func(vs []Variant) int {
			seen = vs
			return 2
		})
		if got := lastLoaded(t, uris); got != "http://example.com/hi.m3u8" {
			t.Fatal(got)
		}
		if len(seen) != 4 || seen[0].Bandwidth != 1280000 || !reflect.DeepEqual(seen[3].Codecs, []string{"mp4a.40.5"}) {
			t.Fatalf("variants shown: %+v", seen)
		}
	})
	t.Run("audio rendition with default", func(t *testing.T) {
		// 8.6, with the video variant chosen: the AUDIO group has URIs, so
		// the DEFAULT=YES rendition replaces the variant's own playlist.
		_, uris := openMaster(t, rfcAudio, func([]Variant) int { return 1 })
		if got := lastLoaded(t, uris); got != "http://example.com/dir/main/english-audio.m3u8" {
			t.Fatal(got)
		}
	})
	t.Run("audio rendition without default", func(t *testing.T) {
		m := "#EXTM3U\n" +
			"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aac\",NAME=\"b\",DEFAULT=NO,URI=\"main/german-audio.m3u8\"\n" +
			"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aac\",NAME=\"c\",DEFAULT=NO,URI=\"commentary/audio-only.m3u8\"\n" +
			"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"aac\",NAME=\"s\",DEFAULT=YES,URI=\"subs.m3u8\"\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=1,AUDIO=\"aac\"\nlow/video-only.m3u8\n"
		_, uris := openMaster(t, m, nil)
		if got := lastLoaded(t, uris); got != "http://example.com/dir/main/german-audio.m3u8" {
			t.Fatal(got)
		}
	})
	t.Run("audio group without URI", func(t *testing.T) {
		m := "#EXTM3U\n" +
			"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aac\",NAME=\"muxed\",DEFAULT=YES\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=1,AUDIO=\"aac\"\nlow/video-only.m3u8\n"
		_, uris := openMaster(t, m, nil)
		if got := lastLoaded(t, uris); got != "http://example.com/dir/low/video-only.m3u8" {
			t.Fatal(got)
		}
	})
}

func TestMediaPlaylistURIsResolveAgainstTheMediaPlaylist(t *testing.T) {
	n := newNet()
	n.put("http://example.com/a/master.m3u8", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n../b/media.m3u8?x=1\n")
	n.put("http://example.com/b/media.m3u8?x=1", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg/1.aac\n#EXT-X-ENDLIST\n")
	n.put("http://example.com/b/seg/1.aac", "ok")
	r, err := NewReader(t.Context(), "http://example.com/a/master.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Next(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.URI != "http://example.com/b/seg/1.aac" || drain(t, s.Body) != "ok" {
		t.Fatalf("segment %+v", s)
	}
}
