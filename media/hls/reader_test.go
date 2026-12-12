package hls

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media"
)

const testBase = "http://radio.example/"

func collect(t *testing.T, r *Reader) []*Segment {
	t.Helper()
	var out []*Segment
	for {
		s, err := r.Next(t.Context())
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
}

func TestVODPlaysAllSegments(t *testing.T) {
	n := newNet()
	n.put(testBase+"vod.m3u8", rfcSimple)
	for _, f := range []string{"first", "second", "third"} {
		n.put("http://media.example.com/"+f+".ts", f)
	}
	// The playlist URI differs from the one the segments name, so the
	// segment URIs are absolute already.
	clk := newClock()
	r, err := NewReader(t.Context(), testBase+"vod.m3u8", clk.opts(n))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range collect(t, r) {
		got = append(got, fmt.Sprint(s.Sequence, s.Duration, s.Discontinuity))
		// collect leaves each body for Next to close.
		_ = s
	}
	want := []string{"0 9.009s false", "1 9.009s false", "2 3.003s false"}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Fatalf("got %v want %v", got, want)
	}
	if len(clk.sleeps) != 0 {
		t.Fatalf("slept %v for a finished playlist", clk.sleeps)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if n.openBodies() != 0 {
		t.Fatalf("%d bodies left open", n.openBodies())
	}
	if _, err := r.Next(t.Context()); err == nil {
		t.Fatal("Next after Close")
	}
}

func TestNextClosesPreviousBody(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,Now Playing\na.aac\n#EXTINF:2,\nb.aac\n#EXT-X-ENDLIST\n")
	n.put(testBase+"a.aac", "AAA")
	n.put(testBase+"b.aac", "BBB")
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Next(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Now Playing" || s.URI != testBase+"a.aac" {
		t.Fatalf("segment: %+v", s)
	}
	if n.openBodies() != 1 {
		t.Fatalf("open bodies %d", n.openBodies())
	}
	s2, err := r.Next(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n.openBodies() != 1 {
		t.Fatalf("after Next: open bodies %d, want only the new one", n.openBodies())
	}
	if got := drain(t, s2.Body); got != "BBB" {
		t.Fatalf("body %q", got)
	}
	if err := s.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(t.Context()); err != io.EOF {
		t.Fatalf("got %v, want EOF", err)
	}
}

// livePlaylist writes a live playlist for a window of one-second... six
// second segments with target duration 6.
func livePlaylist(first, count int, end bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:6\n#EXT-X-MEDIA-SEQUENCE:%d\n", first)
	for i := first; i < first+count; i++ {
		fmt.Fprintf(&b, "#EXTINF:6.000,\ns%d.aac\n", i)
	}
	if end {
		b.WriteString("#EXT-X-ENDLIST\n")
	}
	return b.String()
}

// TestLiveWindow slides a live window over several reloads and checks the
// order of the segments and the reload delays of RFC 8216 section 6.3.4.
func TestLiveWindow(t *testing.T) {
	n := newNet()
	for i := 0; i < 60; i++ {
		n.put(fmt.Sprintf("%ss%d.aac", testBase, i), fmt.Sprint("seg", i))
	}
	windows := []string{
		livePlaylist(10, 6, false), // load 0, at NewReader: 10..15
		livePlaylist(10, 6, false), // unchanged
		livePlaylist(12, 6, false), // 12..17
		livePlaylist(13, 6, false), // 13..18
		livePlaylist(30, 6, false), // slid past 19..29: 30..35
		livePlaylist(30, 6, true),  // unchanged window, now with ENDLIST
	}
	n.dyn[testBase+"live.m3u8"] = func(i int) string { return windows[min(i, len(windows)-1)] }

	clk := newClock()
	r, err := NewReader(t.Context(), testBase+"live.m3u8", clk.opts(n))
	if err != nil {
		t.Fatal(err)
	}
	type seen struct {
		seq  int64
		disc bool
		body string
	}
	var got []seen
	for _, s := range collect(t, r) {
		got = append(got, seen{s.Sequence, s.Discontinuity, ""})
	}
	// Three target durations are 18 s, so the first load starts at 13.
	// 14 and 15 follow, 16 and 17 arrive with the third load, 18 with the
	// fourth, and 30 follows a skip.
	want := []seen{{13, false, ""}, {14, false, ""}, {15, false, ""}, {16, false, ""}, {17, false, ""},
		{18, false, ""}, {30, true, ""}, {31, false, ""}, {32, false, ""}, {33, false, ""}, {34, false, ""}, {35, false, ""}}
	if len(got) != len(want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("segment %d: got %v want %v", i, got[i], want[i])
		}
	}
	// Load 0 at t=0 changed, so the next load waits a full target (6 s).
	// Load 1 found no change, so the next waits half (3 s). Loads 2 to 4
	// found changes, then the window with ENDLIST is another change.
	wantSleeps := []time.Duration{6 * time.Second, 3 * time.Second, 6 * time.Second, 6 * time.Second, 6 * time.Second}
	if fmt.Sprint(clk.sleeps) != fmt.Sprint(wantSleeps) {
		t.Fatalf("sleeps %v, want %v", clk.sleeps, wantSleeps)
	}
	if n.calls[testBase+"live.m3u8"] != 6 {
		t.Fatalf("%d playlist loads", n.calls[testBase+"live.m3u8"])
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestReloadMeasuredFromLoadStart checks that time spent playing counts
// against the reload delay.
func TestReloadMeasuredFromLoadStart(t *testing.T) {
	n := newNet()
	n.put(testBase+"s10.aac", "x")
	n.put(testBase+"s11.aac", "x")
	windows := []string{livePlaylist(10, 1, false), livePlaylist(10, 2, true)}
	n.dyn[testBase+"live.m3u8"] = func(i int) string { return windows[min(i, 1)] }
	clk := newClock()
	r, err := NewReader(t.Context(), testBase+"live.m3u8", clk.opts(n))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk.t = clk.t.Add(4 * time.Second) // the caller played for four seconds
	if _, err := r.Next(t.Context()); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(clk.sleeps) != fmt.Sprint([]time.Duration{2 * time.Second}) {
		t.Fatalf("sleeps %v", clk.sleeps)
	}
	clk.t = clk.t.Add(time.Minute)
	if _, err := r.Next(t.Context()); err != io.EOF {
		t.Fatal(err)
	}
	if len(clk.sleeps) != 1 {
		t.Fatalf("a late reload must not sleep: %v", clk.sleeps)
	}
}

func TestPlaylistRestartIsDiscontinuity(t *testing.T) {
	n := newNet()
	for _, i := range []int{20, 21, 22, 0, 1, 2} {
		n.put(fmt.Sprintf("%ss%d.aac", testBase, i), "x")
	}
	windows := []string{livePlaylist(20, 3, false), livePlaylist(0, 3, true)}
	n.dyn[testBase+"live.m3u8"] = func(i int) string { return windows[min(i, 1)] }
	r, err := NewReader(t.Context(), testBase+"live.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	var seqs []string
	for _, s := range collect(t, r) {
		seqs = append(seqs, fmt.Sprint(s.Sequence, s.Discontinuity))
	}
	if got := strings.Join(seqs, " "); got != "20 false 21 false 22 false 0 true 1 false 2 false" {
		t.Fatalf("got %s", got)
	}
}

func TestDiscontinuityFlag(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-DISCONTINUITY\n#EXTINF:2,\na\n#EXTINF:2,\nb\n#EXT-X-DISCONTINUITY\n#EXTINF:2,\nc\n#EXT-X-ENDLIST\n")
	for _, f := range []string{"a", "b", "c"} {
		n.put(testBase+f, f)
	}
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	var flags []bool
	for _, s := range collect(t, r) {
		flags = append(flags, s.Discontinuity)
	}
	if fmt.Sprint(flags) != "[true false true]" {
		t.Fatalf("flags %v", flags)
	}
}

func TestCancelDuringLiveWait(t *testing.T) {
	n := newNet()
	n.put(testBase+"s10.aac", "x")
	n.put(testBase+"live.m3u8", livePlaylist(10, 1, false))
	entered := make(chan struct{})
	o := Options{
		Fetch: n.fetch,
		Sleep: func(ctx context.Context, d time.Duration) error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	r, err := NewReader(t.Context(), testBase+"live.m3u8", o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := r.Next(ctx)
		done <- err
	}()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

// TestDefaultSleepHonoursContext uses the real timer, with a context that is
// canceled at once, so it never waits.
func TestDefaultSleepHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sleepTimer(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if err := sleepTimer(t.Context(), time.Nanosecond); err != nil {
		t.Fatal(err)
	}
}

func TestFetchErrorsAreRetried(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\na\n#EXTINF:2,\nb\n#EXT-X-ENDLIST\n")
	n.put(testBase+"a", "a")
	n.put(testBase+"b", "b")
	boom := errors.New("boom")
	n.fail[testBase+"a"] = boom
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(t.Context()); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	s, err := r.Next(t.Context())
	if err != nil || s.Sequence != 0 {
		t.Fatalf("retry: %v %+v", err, s)
	}
	n.fail[testBase+"p.m3u8"] = boom
	if _, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n)); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestRejectUnsupported(t *testing.T) {
	for name, text := range map[string]string{
		"encryption": rfcEncrypted,
		"fmp4":       "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:2\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:2,\na.m4s\n#EXT-X-ENDLIST\n",
	} {
		n := newNet()
		n.put(testBase+"p.m3u8", text)
		_, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
		if !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A live reload that turns encrypted fails the same way.
	n := newNet()
	n.put(testBase+"s1.aac", "x")
	windows := []string{livePlaylist(1, 1, false), rfcEncrypted}
	n.dyn[testBase+"l.m3u8"] = func(i int) string { return windows[min(i, 1)] }
	r, err := NewReader(t.Context(), testBase+"l.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(t.Context()); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestOptionErrors(t *testing.T) {
	if _, err := NewReader(t.Context(), testBase+"p.m3u8", Options{}); err == nil {
		t.Fatal("no Fetch")
	}
	n := newNet()
	n.put(testBase+"m.m3u8", rfcMaster)
	_, err := NewReader(t.Context(), testBase+"m.m3u8", Options{Fetch: n.fetch, Variant: func([]Variant) int { return 9 }})
	if err == nil {
		t.Fatal("variant index out of range")
	}
}

func TestByteRangeFetch(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:2\n"+
		"#EXTINF:2,\n#EXT-X-BYTERANGE:4@2\nall.aac\n#EXTINF:2,\n#EXT-X-BYTERANGE:3\nall.aac\n#EXT-X-ENDLIST\n")
	n.put(testBase+"all.aac", "..ABCDEFGH")
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for {
		s, err := r.Next(t.Context())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, fmt.Sprintf("%d %d %s", s.Offset, s.Length, drain(t, s.Body)))
	}
	if fmt.Sprint(bodies) != "[2 4 ABCD 6 3 EFG]" {
		t.Fatalf("got %v", bodies)
	}
	if got := n.log[len(n.log)-1]; got != (fetchCall{testBase + "all.aac", 6, 3}) {
		t.Fatalf("last fetch %+v", got)
	}
	if got := n.log[0]; got != (fetchCall{testBase + "p.m3u8", 0, -1}) {
		t.Fatalf("playlist fetch %+v", got)
	}
}
