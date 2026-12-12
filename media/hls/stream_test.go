package hls

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
)

// The MPEG-TS segments in testdata come from ffmpeg run as a black box:
//
//	ffmpeg -f lavfi -i sine=frequency=1000:sample_rate=48000:duration=6 \
//	  -c:a aac -b:a 96k -f hls -hls_time 2 -hls_playlist_type vod run48k.m3u8
//	ffmpeg -f lavfi -i sine=frequency=1000:sample_rate=44100:duration=6 \
//	  -c:a aac -b:a 96k -f hls -hls_time 2 -hls_playlist_type vod run44k.m3u8
//
// The EXTINF values are the ones ffmpeg wrote. Both runs are mono, as the sine
// source is mono.
var (
	run48k = []float64{2.005333, 2.005333, 2.005333, 0.021333}
	run44k = []float64{2.020133, 1.996922, 1.996911, 0.023222}
)

func extinfSum(d []float64) time.Duration {
	var s float64
	for _, x := range d {
		s += x
	}
	return time.Duration(s * float64(time.Second))
}

func tsNet(t *testing.T) *fakeNet {
	t.Helper()
	n := newNet()
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i, d := range run48k {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\nrun48k-%d.ts\n", d, i)
		n.files[fmt.Sprintf("%srun48k-%d.ts", testBase, i)] = readFixture(t, fmt.Sprintf("run48k-%d.ts", i))
	}
	b.WriteString("#EXT-X-DISCONTINUITY\n")
	for i, d := range run44k {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\nrun44k-%d.ts\n", d, i)
		n.files[fmt.Sprintf("%srun44k-%d.ts", testBase, i)] = readFixture(t, fmt.Sprintf("run44k-%d.ts", i))
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	n.put(testBase+"radio.m3u8", b.String())
	return n
}

// decodeAll reads rd until a terminal error and returns the frames and the
// error. io.EOF is the normal end.
func decodeAll(t *testing.T, rd media.Reader[float32]) (frames int, err error) {
	t.Helper()
	buf := make(audio.Buffer[float32], len(rd.PCMFormat().Layout))
	for ch := range buf {
		buf[ch] = make([]float32, 1024)
	}
	for {
		n, err := rd.ReadFrames(buf)
		frames += n
		if err != nil {
			return frames, err
		}
	}
}

// TestStreamThroughDiscontinuity plays a 48 kHz run, a discontinuity and a
// 44.1 kHz run of MPEG-TS segments through one Stream and two media readers.
func TestStreamThroughDiscontinuity(t *testing.T) {
	n := tsNet(t)
	r, err := NewReader(t.Context(), testBase+"radio.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	st := r.Stream(t.Context())

	rd1, err := media.NewReader[float32](t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	if got := rd1.PCMFormat().RateHz; got != 48000 {
		t.Fatalf("first run at %d Hz", got)
	}
	frames1, err := decodeAll(t, rd1)
	if err != io.EOF {
		t.Fatalf("first run ended with %v, want EOF", err)
	}
	_ = rd1.Close()
	if !st.NextRun() {
		t.Fatalf("no second run: %v", st.Err())
	}

	rd2, err := media.NewReader[float32](t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	if got := rd2.PCMFormat().RateHz; got != 44100 {
		t.Fatalf("second run at %d Hz", got)
	}
	frames2, err := decodeAll(t, rd2)
	if err != io.EOF {
		t.Fatalf("second run ended with %v, want EOF", err)
	}
	_ = rd2.Close()
	if st.NextRun() || st.Err() != nil {
		t.Fatalf("a third run: %v", st.Err())
	}

	// The decoded length matches the playlist within one AAC frame
	// of 1024 samples.
	check := func(name string, frames, rate int, want time.Duration) {
		t.Helper()
		got := time.Duration(frames) * time.Second / time.Duration(rate)
		tol := 1024 * time.Second / time.Duration(rate)
		if d := got - want; d > tol || d < -tol {
			t.Errorf("%s: decoded %v, EXTINF total %v (tolerance %v)", name, got, want, tol)
		}
		t.Logf("%s: decoded %v, EXTINF total %v", name, got, want)
	}
	check("48 kHz run", frames1, 48000, extinfSum(run48k))
	check("44.1 kHz run", frames2, 44100, extinfSum(run44k))
	if n.openBodies() != 0 {
		t.Errorf("%d bodies left open", n.openBodies())
	}
}

func TestStreamRuns(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\na\n#EXT-X-DISCONTINUITY\n#EXTINF:2,\nb\n#EXTINF:2,\nc\n#EXT-X-ENDLIST\n")
	n.put(testBase+"a", "AA")
	n.put(testBase+"b", "BB")
	n.put(testBase+"c", "CC")
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	st := r.Stream(t.Context())
	var out []string
	buf := make([]byte, 8)
	for {
		k, err := st.Read(buf)
		if k > 0 {
			out = append(out, string(buf[:k]))
		}
		if err == io.EOF {
			if st.NextRun() {
				out = append(out, "|")
				continue
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(out, ""); got != "AA|BBCC" {
		t.Fatalf("got %q", got)
	}
	if _, err := st.Read(buf); err != io.EOF {
		t.Fatalf("read after EOF: %v", err)
	}
	if n.openBodies() != 0 {
		t.Fatalf("%d bodies left open", n.openBodies())
	}
}

// TestStreamSegmentTitles reads the EXTINF title of the segment each Read
// returns data from, across segments and runs.
func TestStreamSegmentTitles(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,Artist - One\na\n#EXTINF:2,Artist - Two\nb\n"+
		"#EXT-X-DISCONTINUITY\n#EXTINF:2,Ad break\nc\n#EXT-X-ENDLIST\n")
	n.put(testBase+"a", "AA")
	n.put(testBase+"b", "BB")
	n.put(testBase+"c", "CC")
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	st := r.Stream(t.Context())
	if st.Segment() != nil {
		t.Fatal("Segment before the first Read")
	}
	var got []string
	buf := make([]byte, 2) // one segment body per Read
	for {
		k, err := st.Read(buf)
		if k > 0 {
			seg := st.Segment()
			if seg == nil || seg.Body != nil {
				t.Fatalf("Segment() = %+v", seg)
			}
			got = append(got, fmt.Sprintf("%s:%d:%s", buf[:k], seg.Sequence, seg.Title))
		}
		if err == io.EOF {
			if st.NextRun() {
				if seg := st.Segment(); seg == nil || seg.Title != "Ad break" || !seg.Discontinuity {
					t.Fatalf("Segment() after NextRun = %+v", seg)
				}
				continue
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"AA:0:Artist - One", "BB:1:Artist - Two", "CC:2:Ad break"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestStreamFirstSegmentDiscontinuityIsSilent(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-DISCONTINUITY\n#EXTINF:2,\na\n#EXT-X-ENDLIST\n")
	n.put(testBase+"a", "AA")
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r.Stream(t.Context()))
	if err != nil || string(b) != "AA" {
		t.Fatalf("got %q, %v", b, err)
	}
}

func TestStreamCancel(t *testing.T) {
	n := newNet()
	n.put(testBase+"s1.aac", "x")
	n.put(testBase+"live.m3u8", livePlaylist(1, 1, false))
	o := Options{Fetch: n.fetch, Sleep: func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	r, err := NewReader(t.Context(), testBase+"live.m3u8", o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	st := r.Stream(ctx)
	buf := make([]byte, 4)
	if k, err := st.Read(buf); err != nil || k != 1 {
		t.Fatalf("first read: %d %v", k, err)
	}
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := st.Read(buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

// adtsFrames splits an ADTS stream into its frames (ISO/IEC 14496-3, table
// 1.A.5: the 13-bit aac_frame_length spans bytes 3 to 5).
func adtsFrames(t *testing.T, b []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(b) > 0 {
		if len(b) < 7 || b[0] != 0xFF || b[1]&0xF0 != 0xF0 {
			t.Fatalf("not an ADTS frame: % x", b[:min(len(b), 8)])
		}
		n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5
		if n < 7 || n > len(b) {
			t.Fatalf("frame length %d of %d", n, len(b))
		}
		out = append(out, b[:n])
		b = b[n:]
	}
	return out
}

// id3Timestamp is the ID3v2.4 tag that starts a packed audio segment. Its PRIV
// frame has the owner "com.apple.streaming.transportStreamTimestamp" and the
// 33-bit timestamp in 8 big-endian bytes (RFC 8216 section 3.4).
func id3Timestamp(pts90k uint64) []byte {
	owner := "com.apple.streaming.transportStreamTimestamp\x00"
	payload := append([]byte(owner), make([]byte, 8)...)
	for i := 0; i < 8; i++ {
		payload[len(owner)+i] = byte(pts90k >> (56 - 8*i))
	}
	syncsafe := func(n int) []byte {
		return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	}
	frame := append([]byte("PRIV"), syncsafe(len(payload))...)
	frame = append(frame, 0, 0)
	frame = append(frame, payload...)
	tag := append([]byte("ID3\x04\x00\x00"), syncsafe(len(frame))...)
	return append(tag, frame...)
}

// TestPackedAudioADTS plays raw ADTS segments, each with the ID3 timestamp tag
// that section 3.4 requires, through Stream and media.NewReader, and compares
// the audio with the same ADTS stream read as one file.
func TestPackedAudioADTS(t *testing.T) {
	adts := readFixture(t, "packed.adts")
	frames := adtsFrames(t, adts)
	const perSegment = 30
	n := newNet()
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:5\n")
	var segs int
	for i := 0; i < len(frames); i += perSegment {
		seg := id3Timestamp(uint64(90000 + i*1024*90000/44100))
		for _, f := range frames[i:min(i+perSegment, len(frames))] {
			seg = append(seg, f...)
		}
		name := fmt.Sprintf("pk%d.aac", segs)
		n.files[testBase+name] = seg
		fmt.Fprintf(&pl, "#EXTINF:0.696,\n%s\n", name)
		segs++
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	n.put(testBase+"packed.m3u8", pl.String())
	if segs < 3 {
		t.Fatalf("only %d segments", segs)
	}

	r, err := NewReader(t.Context(), testBase+"packed.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	rd, err := media.NewReader[float32](t.Context(), r.Stream(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	got, err := decodeAll(t, rd)
	if err != io.EOF {
		t.Fatalf("ended with %v", err)
	}

	whole, err := media.NewReader[float32](t.Context(), bytes.NewReader(adts))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = whole.Close() }()
	want, err := decodeAll(t, whole)
	if err != io.EOF {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("segments decode to %d frames, the whole file to %d", got, want)
	}
	if rate := rd.PCMFormat().RateHz; rate != 44100 {
		t.Fatalf("rate %d", rate)
	}
}

// TestShortRunPlays checks that a run shorter than the media reader's 64 KiB
// probe window opens and plays, and that the next run follows.
func TestShortRunPlays(t *testing.T) {
	n := tsNet(t)
	n.put(testBase+"short.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n"+
		"#EXTINF:2.005333,\nrun48k-0.ts\n#EXT-X-DISCONTINUITY\n"+
		"#EXTINF:2.020133,\nrun44k-0.ts\n#EXTINF:1.996922,\nrun44k-1.ts\n#EXT-X-ENDLIST\n")
	r, err := NewReader(t.Context(), testBase+"short.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	st := r.Stream(t.Context())
	rd1, err := media.NewReader[float32](t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	if rd1.PCMFormat().RateHz != 48000 {
		t.Fatalf("rate %d", rd1.PCMFormat().RateHz)
	}
	frames1, err := decodeAll(t, rd1)
	if err != io.EOF {
		t.Fatalf("short run ended with %v", err)
	}
	_ = rd1.Close()
	if want := extinfSum(run48k[:1]); time.Duration(frames1)*time.Second/48000-want > 21*time.Millisecond ||
		want-time.Duration(frames1)*time.Second/48000 > 21*time.Millisecond {
		t.Fatalf("short run decoded %d frames, EXTINF %v", frames1, want)
	}
	if !st.NextRun() {
		t.Fatal(st.Err())
	}
	rd2, err := media.NewReader[float32](t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd2.Close() }()
	if rd2.PCMFormat().RateHz != 44100 {
		t.Fatalf("rate %d", rd2.PCMFormat().RateHz)
	}
	if _, err := decodeAll(t, rd2); err != io.EOF {
		t.Fatal(err)
	}
}

func TestStreamID3Handling(t *testing.T) {
	tag := func(body string, flags byte) []byte {
		h := []byte{'I', 'D', '3', 4, 0, flags, 0, 0, 0, byte(len(body))}
		out := append(h, body...)
		if flags&0x10 != 0 {
			out = append(out, "3DI\x04\x00\x10\x00\x00\x00\x00"...)
			out[9] = byte(len(body)) // size excludes the footer
		}
		return out
	}
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\na\n#EXTINF:2,\nb\n#EXTINF:2,\nc\n"+
		"#EXTINF:2,\nd\n#EXTINF:2,\ne\n#EXT-X-DISCONTINUITY\n#EXTINF:2,\nf\n#EXT-X-ENDLIST\n")
	n.files[testBase+"a"] = append(tag("first", 0), "AAAA"...)                       // kept: first segment
	n.files[testBase+"b"] = append(append(tag("x", 0), tag("yy", 0x10)...), "BB"...) // two tags, one with a footer
	n.files[testBase+"c"] = []byte("CC")                                             // no tag
	n.files[testBase+"d"] = []byte("ID")                                             // shorter than a tag header
	n.files[testBase+"e"] = tag("long tag past the end", 0)[:15]                     // tag truncated
	n.files[testBase+"f"] = append(tag("kept", 0), "FF"...)                          // kept: after a discontinuity
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	st := r.Stream(t.Context())
	var out bytes.Buffer
	for {
		if _, err := io.Copy(&out, st); err != nil {
			t.Fatal(err)
		}
		if !st.NextRun() {
			break
		}
		out.WriteString("|")
	}
	want := string(tag("first", 0)) + "AAAA" + "BB" + "CC" + "ID" + "|" + string(tag("kept", 0)) + "FF"
	if out.String() != want {
		t.Fatalf("got %q\nwant %q", out.String(), want)
	}
}

func TestNextRunSkipsRestOfRun(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\na\n#EXTINF:2,\nb\n#EXT-X-DISCONTINUITY\n#EXTINF:2,\nc\n#EXT-X-ENDLIST\n")
	for _, f := range []string{"a", "b", "c"} {
		n.put(testBase+f, strings.ToUpper(f)+strings.ToUpper(f))
	}
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	st := r.Stream(t.Context())
	if !st.NextRun() {
		t.Fatal(st.Err())
	}
	b, err := io.ReadAll(st)
	if err != nil || string(b) != "CC" {
		t.Fatalf("got %q, %v", b, err)
	}
	if st.NextRun() {
		t.Fatal("run after ENDLIST")
	}
	if n.openBodies() != 0 {
		t.Fatalf("%d bodies left open", n.openBodies())
	}
}

func TestStreamErrorEndsStream(t *testing.T) {
	n := newNet()
	n.put(testBase+"p.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\na\n#EXT-X-ENDLIST\n")
	boom := errors.New("boom")
	n.fail[testBase+"a"] = boom
	r, err := NewReader(t.Context(), testBase+"p.m3u8", newClock().opts(n))
	if err != nil {
		t.Fatal(err)
	}
	st := r.Stream(t.Context())
	if _, err := st.Read(make([]byte, 4)); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if st.NextRun() || !errors.Is(st.Err(), boom) {
		t.Fatalf("NextRun after error, Err %v", st.Err())
	}
}
