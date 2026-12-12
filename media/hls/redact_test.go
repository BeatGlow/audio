package hls

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

const secret = "s3cr3t"

// checkRedacted fails when err's text holds a query, fragment or userinfo.
func checkRedacted(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: no error", name)
	}
	if msg := err.Error(); strings.ContainsAny(msg, "?#") || strings.Contains(msg, secret) {
		t.Errorf("%s: error leaks URI parts: %s", name, msg)
	}
}

func TestRedactURI(t *testing.T) {
	for in, want := range map[string]string{
		"https://u:" + secret + "@cdn.example/live/a.m3u8?token=" + secret + "#t": "https://cdn.example/live/a.m3u8",
		"https://cdn.example?k=" + secret:                                         "https://cdn.example",
		"seg/1.ts?sig=" + secret:                                                  "seg/1.ts",
		"https://cdn.example/":                                                    "https://cdn.example/",
	} {
		if got := redactURI(in); got != want {
			t.Errorf("redactURI(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every error the package builds from a playlist URI drops the userinfo,
// query and fragment, which can carry access tokens.
func TestErrorsRedactURIs(t *testing.T) {
	const base = "https://u:" + secret + "@cdn.example/"
	tok := "?token=" + secret + "#frag"

	// A Fetch error that repeats the URI, as a *url.Error from net/http does.
	n := newNet()
	n.fail[base+"p.m3u8"+tok] = &url.Error{Op: "Get", URL: base + "p.m3u8" + tok, Err: errors.New("refused")}
	_, err := NewReader(t.Context(), base+"p.m3u8"+tok, newClock().opts(n))
	checkRedacted(t, "fetch playlist", err)
	if _, ok := errors.AsType[*url.Error](err); !ok {
		t.Error("the Fetch error is no longer reachable with errors.As")
	}

	// A playlist URI that does not parse.
	_, err = NewReader(t.Context(), "https://cdn.example/\x7f"+tok, newClock().opts(newNet()))
	checkRedacted(t, "playlist URI", err)

	// A variant that is itself a multivariant playlist.
	n = newNet()
	n.put(base+"m.m3u8"+tok, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nv.m3u8"+tok+"\n")
	n.put(base+"v.m3u8"+tok, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nv.m3u8\n")
	_, err = NewReader(t.Context(), base+"m.m3u8"+tok, newClock().opts(n))
	checkRedacted(t, "nested variant", err)

	// A segment URI that does not parse, and an attribute list with junk
	// after a quoted URI.
	for name, body := range map[string]string{
		"segment URI":    "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nhttp://h/\x7f" + tok + "\n",
		"attribute junk": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1,X=\"" + tok + "\"junk\nv.m3u8\n",
	} {
		n = newNet()
		n.put(base+"p.m3u8", body)
		_, err = NewReader(t.Context(), base+"p.m3u8", newClock().opts(n))
		checkRedacted(t, name, err)
	}

	// A segment fetch error.
	n = newNet()
	n.put(base+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\na"+tok+"\n#EXT-X-ENDLIST\n")
	n.fail[base+"a"+tok] = &url.Error{Op: "Get", URL: base + "a" + tok, Err: errors.New("refused")}
	r, err := NewReader(t.Context(), base+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Next(t.Context())
	checkRedacted(t, "fetch segment", err)
}
