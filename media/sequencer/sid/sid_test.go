package sid_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/sequencer/all"
	"github.com/BeatGlow/audio/media/sequencer/sid"
)

const tuneDir = "testdata"

func readTune(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(tuneDir, name+".sid"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func tuneNames(t testing.TB) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(tuneDir, "*.sid"))
	if err != nil || len(files) == 0 {
		t.Skip("no test tunes")
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = filepath.Base(f[:len(f)-len(".sid")])
	}
	return names
}

// render reads frames of the left channel from a source.
func render(t testing.TB, src audio.Source[int32], frames int) []int32 {
	t.Helper()
	out := make([]int32, 0, frames)
	buf := audio.NewBuffer[int32](2, 4096)
	for len(out) < frames {
		n := min(frames-len(out), 4096)
		chunk := audio.Buffer[int32]{buf[0][:n], buf[1][:n]}
		got, err := src.ReadFrames(chunk)
		out = append(out, buf[0][:got]...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if got == 0 {
			t.Fatal("read no frames")
		}
		for i := 0; i < got; i++ {
			if buf[0][i] != buf[1][i] {
				t.Fatalf("channels differ at frame %d", len(out)-got+i)
			}
		}
	}
	return out
}

func source(t testing.TB, data []byte, rate int, opts ...sid.Option) audio.Source[int32] {
	t.Helper()
	m, err := sid.Load(bytes.NewReader(data), opts...)
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(context.Background(), rate)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func rms(x []int32) float64 {
	var sum float64
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(max(len(x), 1)))
}

func TestTunesPlayAudibleStereoPCM(t *testing.T) {
	for _, name := range tuneNames(t) {
		t.Run(name, func(t *testing.T) {
			src := source(t, readTune(t, name), 44100, sid.WithDuration(time.Hour))
			if f := src.PCMFormat(); f.RateHz != 44100 || len(f.Layout) != 2 || f.Encoding.Bits != 16 {
				t.Fatalf("format = %+v", f)
			}
			pcm := render(t, src, 44100*4)
			if len(pcm) != 44100*4 {
				t.Fatalf("read %d frames", len(pcm))
			}
			if r := rms(pcm[44100:]); r < 50 {
				t.Fatalf("rms %.1f: the tune is silent", r)
			}
			for _, v := range pcm {
				if v < -32768 || v > 32767 {
					t.Fatalf("sample %d outside 16 bits", v)
				}
			}
		})
	}
}

func TestMetadata(t *testing.T) {
	m, err := sid.Load(bytes.NewReader(readTune(t, "Maduplec3")))
	if err != nil {
		t.Fatal(err)
	}
	md := m.Metadata()
	if md.Title() != "Maduplec3" || len(md.Artists()) != 1 || md.Artists()[0] == "" {
		t.Fatalf("title %q artists %q", md.Title(), md.Artists())
	}
	if md.TrackCount() != 2 || md.TrackNumber() != 2 {
		t.Fatalf("track %d of %d, want the start song 2 of 2", md.TrackNumber(), md.TrackCount())
	}
}

func TestMetadataReadsWindows1252(t *testing.T) {
	data := bytes.Clone(readTune(t, "Advanced"))
	copy(data[0x36:0x56], make([]byte, 32))
	copy(data[0x36:], []byte("Caf\xe9 \x80"))
	m, err := sid.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Metadata().Artists(); len(got) != 1 || got[0] != "Café €" {
		t.Fatalf("artists = %q", got)
	}
}

func TestSubtuneSelection(t *testing.T) {
	data := readTune(t, "Guldkornekspressen_Jingles")
	load := func(opts ...sid.Option) *sid.Module {
		m, err := sid.Load(bytes.NewReader(data), opts...)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if got := load().Metadata().TrackNumber(); got != 1 {
		t.Fatalf("default subtune %d", got)
	}
	if got := load(sid.WithSubtune(4)).Metadata().TrackNumber(); got != 4 {
		t.Fatalf("WithSubtune: subtune %d", got)
	}
	pcm := func(n int) []int32 {
		src, err := load(sid.WithSubtune(n)).NewSource(context.Background(), 22050)
		if err != nil {
			t.Fatal(err)
		}
		return render(t, src, 22050*2)
	}
	a, b := pcm(1), pcm(4)
	same := true
	for i := range a {
		if a[i] != b[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("subtunes 1 and 4 render the same audio")
	}
	for _, n := range []int{10, -1} {
		if _, err := sid.Load(bytes.NewReader(data), sid.WithSubtune(n)); err == nil {
			t.Fatalf("subtune %d of 9 loaded", n)
		}
	}
}

func TestMediaTrackSelectsTheSubtune(t *testing.T) {
	data := readTune(t, "Guldkornekspressen_Jingles")
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithTrack(3), media.WithRateHz(44100))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if md := r.Metadata(); md.TrackNumber() != 3 || md.TrackCount() != 9 {
		t.Fatalf("track %d of %d", md.TrackNumber(), md.TrackCount())
	}
	// The track wins over the option, which wins over the start song.
	m, err := sid.Sequencer.Load(t.Context(), bytes.NewReader(data), media.LoadOptions{Track: 5, TrackSelected: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Metadata().TrackNumber(); got != 5 {
		t.Fatalf("subtune %d", got)
	}
	if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithTrack(10)); !errors.Is(err, audio.ErrInvalidTrack) {
		t.Fatalf("track 10 of 9: %v", err)
	}
	if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithTrack(0)); !errors.Is(err, audio.ErrInvalidTrack) || !strings.HasPrefix(err.Error(), "sid: ") {
		t.Fatalf("track 0: %v, want a sid: ErrInvalidTrack", err)
	}
}

func TestTrackSelectionUnsupportedOnModule(t *testing.T) {
	data, err := os.ReadFile("../../../internal/test/sequencer/module-replay/testdata/ode-to-joy.mod")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithTrack(1)); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("error = %v", err)
	}
}

func TestRegisteredFormat(t *testing.T) {
	data := readTune(t, "Advanced")
	info, err := media.Probe(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != sid.Name || info.Metadata.Title() != "Advanced" {
		t.Fatalf("probe: container %q title %q", info.Container, info.Metadata.Title())
	}
	if ok, err := sid.Sequencer.Probe(t.Context(), bytes.NewReader([]byte("PSID\x00\x09junk")), 10); err != nil || ok {
		t.Fatalf("version 9 probed as %v, %v", ok, err)
	}
	if ok, _ := sid.Sequencer.Probe(t.Context(), bytes.NewReader([]byte("RIFF\x00\x02junk")), 10); ok {
		t.Fatal("RIFF probed as a tune")
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	data := readTune(t, "Advanced")
	for name, in := range map[string][]byte{
		"empty":     nil,
		"magic":     append([]byte("XSID"), data[4:]...),
		"truncated": data[:0x40],
	} {
		if _, err := sid.Load(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	rsid := bytes.Clone(data)
	copy(rsid, "RSID")
	if _, err := sid.Load(bytes.NewReader(rsid)); err == nil {
		t.Error("RSID with a play address loaded")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := sid.Sequencer.Load(ctx, bytes.NewReader(data), media.LoadOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled load: %v", err)
	}
}

func TestKnownLengthEndsTheStream(t *testing.T) {
	data := readTune(t, "Ninjackie")
	m, err := sid.Load(bytes.NewReader(data), sid.WithDuration(1500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(t.Context(), 32000)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := src.(audio.FrameCounter).FrameCount(); !ok || n != 48000 {
		t.Fatalf("frame count %d, %v", n, ok)
	}
	pcm := render(t, src, 100000)
	if len(pcm) != 48000 {
		t.Fatalf("read %d frames, want 48000", len(pcm))
	}
	buf := audio.NewBuffer[int32](2, 16)
	if n, err := src.ReadFrames(buf); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read after the end: %d, %v", n, err)
	}
}

func TestSongLengthsDatabase(t *testing.T) {
	data := readTune(t, "Ninjackie")
	// A database keyed by the file's MD5 gives the length of the subtune.
	sum := md5Hex(data)
	db, err := sid.ParseSongLengths(bytes.NewReader([]byte("[Database]\n" + sum + "=0:02.500\n")))
	if err != nil {
		t.Fatal(err)
	}
	src := source(t, data, 48000, sid.WithSongLengths(db))
	if n, ok := src.(audio.FrameCounter).FrameCount(); !ok || n != 120000 {
		t.Fatalf("frame count %d, %v", n, ok)
	}
	m, _ := sid.Load(bytes.NewReader(data), sid.WithSongLengths(db))
	var length string
	for _, f := range m.Metadata().SourceTags() {
		if f.Name == "length" {
			length = f.Values[0]
		}
	}
	if length != "0:02.500" {
		t.Fatalf("length tag %q", length)
	}
	// Without a database entry the module has no length; the scan finds one
	// while the tune plays.
	m, _ = sid.Load(bytes.NewReader(data), sid.WithSongLengths(nil))
	for _, f := range m.Metadata().SourceTags() {
		if f.Name == "length" {
			t.Fatalf("length tag %q without a database", f.Values[0])
		}
	}
	// An explicit duration beats the database.
	src = source(t, data, 48000, sid.WithSongLengths(db), sid.WithDuration(time.Second))
	if n, _ := src.(audio.FrameCounter).FrameCount(); n != 48000 {
		t.Fatalf("explicit duration gave %d frames", n)
	}
}

func TestBuiltinDatabaseIsConsulted(t *testing.T) {
	// The builtin database knows tunes of HVSC; none of the six fixtures is
	// required to be in it, so only the lookup path is checked: an unknown
	// tune has no length and the stream does not end.
	data := bytes.Clone(readTune(t, "Advanced"))
	copy(data[0x16:], []byte("Not In HVSC At All"))
	src := source(t, data, 8000)
	if _, ok := src.(audio.FrameCounter).FrameCount(); ok {
		t.Fatal("a made-up tune has a known length")
	}
	if n := len(render(t, src, 8000*3)); n != 8000*3 {
		t.Fatalf("read %d frames", n)
	}
}

func TestModelChangesTheSound(t *testing.T) {
	data := readTune(t, "Supernova")
	a := render(t, source(t, data, 44100, sid.WithModel(sid.Model6581)), 44100*2)
	b := render(t, source(t, data, 44100, sid.WithModel(sid.Model8580)), 44100*2)
	var diff float64
	for i := range a {
		diff += math.Abs(float64(a[i] - b[i]))
	}
	if diff/float64(len(a)) < 10 {
		t.Fatalf("6581 and 8580 differ by %.2f per frame", diff/float64(len(a)))
	}
	auto := render(t, source(t, data, 44100), 44100*2)
	for i := range a {
		if a[i] != auto[i] {
			t.Fatalf("header model 6581 differs from forced 6581 at frame %d", i)
		}
	}
}

func TestSeekMatchesPlayThrough(t *testing.T) {
	for _, name := range tuneNames(t) {
		t.Run(name, func(t *testing.T) {
			const rate = 44100
			data := readTune(t, name)
			ref := render(t, source(t, data, rate, sid.WithDuration(time.Hour)), rate*8)
			for _, at := range []int{rate * 5 / 2, rate * 7, 1000} {
				src := source(t, data, rate, sid.WithDuration(time.Hour))
				render(t, src, 5000) // Start playing first: a forward seek from a running source.
				if err := src.(audio.FrameSeeker).SeekFrame(int64(at)); err != nil {
					t.Fatal(err)
				}
				got := render(t, src, rate/2)
				want := ref[at : at+rate/2]
				var errSum float64
				for i := range got {
					d := float64(got[i] - want[i])
					errSum += d * d
				}
				signal := rms(want)
				if noise := math.Sqrt(errSum / float64(len(got))); noise > 0.01*signal+2 {
					t.Errorf("seek to %d: error rms %.1f against signal rms %.1f", at, noise, signal)
				}
			}
			// A backward seek restarts the tune.
			src := source(t, data, rate, sid.WithDuration(time.Hour))
			render(t, src, rate*2)
			if err := src.(audio.FrameSeeker).SeekFrame(0); err != nil {
				t.Fatal(err)
			}
			got := render(t, src, 4000)
			for i := range got {
				if got[i] != ref[i] {
					t.Fatalf("after seeking to 0, frame %d is %d, want %d", i, got[i], ref[i])
				}
			}
		})
	}
}

func TestSeekToTheEnd(t *testing.T) {
	src := source(t, readTune(t, "Ninjackie"), 8000, sid.WithDuration(2*time.Second))
	seeker := src.(audio.FrameSeeker)
	if err := seeker.SeekFrame(1 << 40); err != nil {
		t.Fatal(err)
	}
	if n, err := src.ReadFrames(audio.NewBuffer[int32](2, 8)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read at the end: %d, %v", n, err)
	}
	if err := seeker.SeekFrame(-1); err == nil {
		t.Fatal("negative seek accepted")
	}
}

func TestCanceledContextStopsReads(t *testing.T) {
	m, err := sid.Load(bytes.NewReader(readTune(t, "Advanced")))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	src, err := m.NewSource(ctx, 8000)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := src.ReadFrames(audio.NewBuffer[int32](2, 64)); !errors.Is(err, context.Canceled) {
		t.Fatalf("read: %v", err)
	}
	if _, err := m.NewSource(ctx, 8000); !errors.Is(err, context.Canceled) {
		t.Fatalf("source: %v", err)
	}
}

func TestStandardClockFollowsTheHeader(t *testing.T) {
	// An NTSC header changes the frame rate and the chip clock, so a
	// vertical blank tune renders other samples.
	pal := bytes.Clone(readTune(t, "Advanced"))
	ntsc := bytes.Clone(pal)
	flags := binary.BigEndian.Uint16(ntsc[0x76:])
	binary.BigEndian.PutUint16(ntsc[0x76:], flags&^0x0c|0x08)
	a := render(t, source(t, pal, 44100), 44100*3)
	b := render(t, source(t, ntsc, 44100), 44100*3)
	if rms(b[44100:]) < 50 {
		t.Fatal("the NTSC tune is silent")
	}
	same := true
	for i := range a {
		if a[i] != b[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("PAL and NTSC headers render the same audio")
	}
}

func TestSecondSIDFromTheHeaderPlays(t *testing.T) {
	data := bytes.Clone(readTune(t, "Advanced"))
	binary.BigEndian.PutUint16(data[4:], 3)
	data[0x7a] = 0x42 // Second SID at $D420.
	pcm := render(t, source(t, data, 44100, sid.WithDuration(time.Hour), sid.WithStereo(0)), 44100*3)
	if rms(pcm[44100:]) < 50 {
		t.Fatal("the tune with a second SID is silent")
	}
}

// A tune with no Songlengths entry gets its length from the background scan:
// the start of the final silence, or one pass of a loop without the intro.
func TestScanSetsTheLengthOfAnUnlistedTune(t *testing.T) {
	for _, tc := range []struct {
		tune string
		want time.Duration
		tol  time.Duration
	}{
		{"Guldkornekspressen_Jingles", 2753 * time.Millisecond, 100 * time.Millisecond},
		{"Ninjackie", 38305 * time.Millisecond, 500 * time.Millisecond},
	} {
		t.Run(tc.tune, func(t *testing.T) {
			m, err := sid.Load(bytes.NewReader(readTune(t, tc.tune)), sid.WithSongLengths(nil))
			if err != nil {
				t.Fatal(err)
			}
			src, err := m.NewSource(t.Context(), 8000)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := src.(sid.LengthWaiter).WaitLength(t.Context())
			if !ok || got < tc.want-tc.tol || got > tc.want+tc.tol {
				t.Fatalf("length %s, %v, want %s +- %s", got, ok, tc.want, tc.tol)
			}
			n, known := src.(audio.FrameCounter).FrameCount()
			if !known || n != int64(got.Seconds()*8000+0.5) {
				t.Fatalf("frame count %d, %v, want the scanned length", n, known)
			}
			if pcm := render(t, src, int(n)+8000); int64(len(pcm)) != n {
				t.Fatalf("read %d frames, want %d", len(pcm), n)
			}
		})
	}
}
