package midi_test

import (
	"bytes"
	"context"
	"io"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer/midi"
)

// buildDense returns a format 0 file with overlapping notes on several
// channels for about seconds seconds at 120 bpm, with a GM reset SysEx.
func buildDense(seconds int) []byte {
	var trk []byte
	trk = append(trk, 0, 0xFF, 0x51, 3, 0x07, 0xA1, 0x20) // 120 bpm
	trk = append(trk, 0, 0xF0, 5, 0x7E, 0x7F, 0x09, 0x01, 0xF7)
	for ch := byte(0); ch < 4; ch++ {
		trk = append(trk, 0, 0xC0|ch, ch*7)
	}
	// 480 ticks per quarter note, 2 quarters per second: 120 ticks is 125 ms.
	steps := seconds * 8
	for i := 0; i < steps; i++ {
		ch := byte(i % 4)
		note := byte(48 + (i*7)%24)
		delta := byte(120) // single byte, below 128
		if i == 0 {
			delta = 0
		}
		trk = append(trk, delta, 0x90|ch, note, byte(60+i%50))
		if i >= 3 {
			trk = append(trk, 0, 0x80|byte((i-3)%4), byte(48+((i-3)*7)%24), 0)
		}
	}
	trk = append(trk, 0, 0xFF, 0x2F, 0)
	var b bytes.Buffer
	b.WriteString("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk")
	n := len(trk)
	b.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	b.Write(trk)
	return b.Bytes()
}

// readAll renders r to the end in blocks of size frames.
func readAll(t *testing.T, r interface {
	ReadFrames(audio.Buffer[int32]) (int, error)
}, size int) [2][]int32 {
	t.Helper()
	var out [2][]int32
	buf := audio.NewBuffer[int32](2, size)
	for {
		n, err := r.ReadFrames(buf)
		out[0] = append(out[0], buf[0][:n]...)
		out[1] = append(out[1], buf[1][:n]...)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func newDense(t *testing.T, seconds int) *midi.Module {
	t.Helper()
	m, err := midi.Load(bytes.NewReader(buildDense(seconds)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSeekMatchesReadingFromStart(t *testing.T) {
	const rate = 4000
	m := newDense(t, 2)
	ref, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		t.Fatal(err)
	}
	want := readAll(t, ref, 777)
	total := len(want[0])
	targets := []int{0, 999, rate + 123, total - 1}
	for i, target := range targets {
		for _, size := range []int{[]int{97, 4096}[i%2]} {
			r, err := midi.NewReplay[int32](m, rate)
			if err != nil {
				t.Fatal(err)
			}
			// Read a little first so that a forward seek and a seek
			// from the middle both occur.
			if _, err := r.ReadFrames(audio.NewBuffer[int32](2, 3000)); err != nil {
				t.Fatal(err)
			}
			if err := r.SeekFrame(int64(target)); err != nil {
				t.Fatalf("SeekFrame(%d): %v", target, err)
			}
			got := readAll(t, r, size)
			for ch := range got {
				if !slices.Equal(got[ch], want[ch][target:]) {
					t.Fatalf("target %d, size %d, channel %d: output differs from reading from the start", target, size, ch)
				}
			}
		}
	}
}

func TestSeekBackwardAndRepeat(t *testing.T) {
	const rate = 4000
	m := newDense(t, 2)
	r, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		t.Fatal(err)
	}
	want := readAll(t, r, 512)
	for _, target := range []int{5000, 500, 5000, 0} {
		if err := r.SeekFrame(int64(target)); err != nil {
			t.Fatal(err)
		}
		got := readAll(t, r, 1000)
		if !slices.Equal(got[0], want[0][target:]) || !slices.Equal(got[1], want[1][target:]) {
			t.Fatalf("seek to %d after a full read differs", target)
		}
	}
}

func TestSeekPastEnd(t *testing.T) {
	const rate = 4000
	m := newDense(t, 1)
	r, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(1 << 40); err != nil {
		t.Fatal(err)
	}
	n, err := r.ReadFrames(audio.NewBuffer[int32](2, 100))
	if n != 0 || err != io.EOF {
		t.Fatalf("ReadFrames after seeking past the end = %d, %v", n, err)
	}
	// Seeking back revives the replay.
	if err := r.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r, 1000); len(got[0]) == 0 {
		t.Fatal("no frames after seeking back to the start")
	}
	if err := r.SeekFrame(-1); err == nil {
		t.Error("SeekFrame(-1) succeeded")
	}
}

func TestSourceSeek(t *testing.T) {
	const rate = 4000
	m := newDense(t, 2)
	src, err := m.NewSource(context.Background(), rate)
	if err != nil {
		t.Fatal(err)
	}
	seeker, ok := src.(audio.FrameSeeker)
	if !ok {
		t.Fatal("source does not implement audio.FrameSeeker")
	}
	want := readAll(t, src, 640)
	if err := seeker.SeekFrame(2345); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, src, 333)
	if !slices.Equal(got[0], want[0][2345:]) || !slices.Equal(got[1], want[1][2345:]) {
		t.Fatal("source output after seeking differs from reading from the start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	src2, err := m.NewSource(ctx, rate)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := src2.(audio.FrameSeeker).SeekFrame(1000); err == nil {
		t.Error("SeekFrame ignored a canceled context")
	}
}

func TestWithTail(t *testing.T) {
	const rate = 4000
	// A note on with no note off sounds until the tail ends.
	file := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00\x04\x00\x90\x3C\x64")
	m, err := midi.Load(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	r, err := midi.NewReplay[int32](m, rate, midi.WithTail(500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(readAll(t, r, 1000)[0]); got > rate/2+1 || got < rate*2/5 {
		t.Errorf("rendered %d frames, want the 0.5 s tail", got)
	}
}

func TestSysExSong(t *testing.T) {
	const rate = 4000
	m := newDense(t, 1)
	r, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		t.Fatal(err)
	}
	loud := false
	for _, v := range readAll(t, r, 1000)[0] {
		loud = loud || v != 0
	}
	if !loud {
		t.Error("a song with a SysEx event rendered only silence")
	}
}

func BenchmarkSeek60s(b *testing.B) {
	const rate = 48000
	m, err := midi.Load(bytes.NewReader(buildDense(70)))
	if err != nil {
		b.Fatal(err)
	}
	r, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		b.Skip(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := r.SeekFrame(0); err != nil {
			b.Fatal(err)
		}
		if err := r.SeekFrame(60 * rate); err != nil {
			b.Fatal(err)
		}
	}
}

// Where a song ends must not depend on how the caller sizes its reads.
func TestEndDoesNotDependOnReadSize(t *testing.T) {
	const rate = 4000
	m := newDense(t, 1)
	var lengths []int
	for _, size := range []int{1000, 333, 4096} {
		r, err := midi.NewReplay[int32](m, rate)
		if err != nil {
			t.Fatal(err)
		}
		lengths = append(lengths, len(readAll(t, r, size)[0]))
	}
	if lengths[0] != lengths[1] || lengths[0] != lengths[2] {
		t.Errorf("song length depends on the read size: %v", lengths)
	}
}

// quietFile holds a note that never ends and turns channel volume to zero
// with the end of track at 0.5 s: the voice stays active while the output
// falls silent.
var quietFile = []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00\x0F" +
	"\x00\x90\x3C\x64" + // note on
	"\x83\x60\xB0\x07\x00" + // 480 ticks (0.5 s at 120 bpm): volume 0
	"\x00\xFF\x2F\x00")

// The tail rule (C, maintainers' choice (#246)): the song ends
// once the output after the last event has stayed below one least
// significant bit for 100 ms, even while voices are active. Without an
// output encoding the bit is 2^-23 of full scale for a float replay and one
// code for an integer replay. The quiet frames stay in the output.
func TestTailEndsAfterQuiet(t *testing.T) {
	const rate = 8000
	const end, hush = rate / 2, rate / 10 // last event at 0.5 s, 100 ms of quiet.
	m, err := midi.Load(bytes.NewReader(quietFile))
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, out [2][]float64, floor float64) {
		t.Helper()
		n := len(out[0])
		if n < end+hush || n > end+rate {
			t.Fatalf("rendered %d frames, want the quiet run to end the song within 1 s of the last event at %d", n, end)
		}
		silent := func(i int) bool { return math.Abs(out[0][i]) < floor && math.Abs(out[1][i]) < floor }
		for i := n - hush; i < n; i++ {
			if !silent(i) {
				t.Fatalf("frame %d of the last 100 ms is %g, %g, not below %g", i, out[0][i], out[1][i], floor)
			}
		}
		if i := n - hush - 1; i >= end && silent(i) {
			t.Fatalf("frame %d before the final quiet run is silent too: the song ended late", i)
		}
	}
	t.Run("float", func(t *testing.T) {
		r, err := midi.NewReplay[float32](m, rate)
		if err != nil {
			t.Fatal(err)
		}
		var out [2][]float64
		buf := audio.NewBuffer[float32](2, 333)
		for {
			n, err := r.ReadFrames(buf)
			for ch := range out {
				for _, v := range buf[ch][:n] {
					out[ch] = append(out[ch], float64(v))
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		check(t, out, 1.0/(1<<23))
	})
	t.Run("int32", func(t *testing.T) {
		r, err := midi.NewReplay[int32](m, rate)
		if err != nil {
			t.Fatal(err)
		}
		got := readAll(t, r, 333)
		var out [2][]float64
		for ch := range out {
			for _, v := range got[ch] {
				out[ch] = append(out[ch], float64(v))
			}
		}
		check(t, out, 1)
	})
}

// releaseFile plays middle C for 0.5 s and ends with the note off, so the
// song's tail is the release of the note.
var releaseFile = []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00\x0F" +
	"\x00\x90\x3C\x64" + // note on
	"\x83\x60\x80\x3C\x00" + // 480 ticks (0.5 s at 120 bpm): note off
	"\x00\xFF\x2F\x00")

// With the output encoding known, the quiet run is measured against its
// bit (C, maintainers' choice (#251)): a song read for 16-bit
// output ends once the release has stayed below 2^-15 of full scale for
// 100 ms, earlier than float output, which keeps 2^-23 and here ends when
// the voice does.
func TestTailUsesOutputBit(t *testing.T) {
	const rate = 8000
	const end, hush = rate / 2, rate / 10
	render := func(opts ...media.ReaderOption) [2][]float64 {
		t.Helper()
		opts = append(opts, media.WithRateHz(rate))
		reader, err := media.NewReader[float32](context.Background(), bytes.NewReader(releaseFile), opts...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Close() }()
		var out [2][]float64
		for ch, plane := range readSource[float32](t, reader) {
			for _, v := range plane {
				out[ch] = append(out[ch], float64(v))
			}
		}
		return out
	}
	float := render()
	pcm16 := render(media.WithOutputEncoding(audio.Encoding{Kind: audio.SignedPCM, Bits: 16}))
	checkQuietEnd(t, pcm16, end, hush, 1.0/(1<<15))
	if len(pcm16[0]) >= len(float[0]) {
		t.Errorf("16-bit output rendered %d frames, float %d: want the 16-bit song to end first", len(pcm16[0]), len(float[0]))
	}
}

// checkQuietEnd checks that out ends with exactly one quiet run of hush
// frames below floor that started at or after the last event at frame end.
func checkQuietEnd(t *testing.T, out [2][]float64, end, hush int, floor float64) {
	t.Helper()
	n := len(out[0])
	if n < end+hush {
		t.Fatalf("rendered %d frames, want at least the last event at %d and %d quiet frames", n, end, hush)
	}
	silent := func(i int) bool { return math.Abs(out[0][i]) < floor && math.Abs(out[1][i]) < floor }
	for i := n - hush; i < n; i++ {
		if !silent(i) {
			t.Fatalf("frame %d of the last 100 ms is %g, %g, not below %g", i, out[0][i], out[1][i], floor)
		}
	}
	if i := n - hush - 1; i >= end && silent(i) {
		t.Fatalf("frame %d before the final quiet run is below %g too: the song ended late", i, floor)
	}
}
