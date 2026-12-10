package midi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer/midi"
	synthmidi "github.com/BeatGlow/audio/synth/midi"
)

// buildSMF returns a format 0 file with a title, a copyright and three notes.
func buildSMF(title, copyright string) []byte {
	var trk []byte
	meta := func(typ byte, data string) {
		trk = append(trk, 0, 0xFF, typ, byte(len(data)))
		trk = append(trk, data...)
	}
	meta(0x03, title)
	meta(0x02, copyright)
	trk = append(trk, 0, 0xFF, 0x51, 3, 0x07, 0xA1, 0x20) // 120 bpm
	trk = append(trk, 0, 0xC0, 0)                         // program 0
	for _, note := range []byte{60, 64, 67} {
		trk = append(trk, 0, 0x90, note, 100)
		trk = append(trk, 0x83, 0x60, 0x80, note, 0) // 480 ticks later
	}
	trk = append(trk, 0, 0xFF, 0x2F, 0)
	var b bytes.Buffer
	b.WriteString("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0")
	b.WriteString("MTrk")
	n := len(trk)
	b.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	b.Write(trk)
	return b.Bytes()
}

func TestProbe(t *testing.T) {
	ctx := context.Background()
	probe := func(data []byte) bool {
		t.Helper()
		ok, err := midi.Sequencer.Probe(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !probe([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0")) {
		t.Error("rejected an MThd header")
	}
	if probe([]byte("MThd\x00\x00\x00\x05")) {
		t.Error("accepted a header length below 6")
	}
	if probe([]byte("RIFF\x00\x00\x00\x06")) {
		t.Error("accepted a RIFF header")
	}
	if probe([]byte("MThd\x00\x00")) || probe(nil) {
		t.Error("accepted short input")
	}
}

func TestSequencerIdentity(t *testing.T) {
	if midi.Sequencer.Name() != "MIDI" {
		t.Errorf("Name = %q", midi.Sequencer.Name())
	}
	if got := midi.Sequencer.Extensions(); len(got) != 3 || got[0] != ".mid" || got[1] != ".midi" || got[2] != ".rmi" {
		t.Errorf("Extensions = %v", got)
	}
	found := false
	for _, tr := range media.Sequencers() {
		found = found || tr.Name() == midi.Name
	}
	if !found {
		t.Error("sequencer not registered")
	}
}

func TestLoadRejectsGarbage(t *testing.T) {
	if _, err := midi.Load(strings.NewReader("this is not a MIDI file at all")); err == nil {
		t.Fatal("Load accepted garbage")
	}
	if _, err := midi.Sequencer.Load(context.Background(), strings.NewReader("garbage"), media.LoadOptions{}); err == nil {
		t.Fatal("Sequencer.Load accepted garbage")
	}
}

func TestMetadata(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(buildSMF("Song", "(c) Nobody")))
	if err != nil {
		t.Fatal(err)
	}
	meta := m.Metadata()
	if meta.Title() != "Song" {
		t.Errorf("Title = %q", meta.Title())
	}
	var copyright string
	for _, f := range meta.SourceTags() {
		if f.Name == "copyright" && len(f.Values) > 0 {
			copyright = f.Values[0]
		}
	}
	if copyright != "(c) Nobody" {
		t.Errorf("copyright = %q", copyright)
	}
}

func TestMetadataLatin1(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(buildSMF("Caf\xe9", "x")))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Metadata().Title(); got != "Café" {
		t.Errorf("Title = %q", got)
	}
}

func TestReplayRendersAndEnds(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(buildSMF("Song", "c")))
	if err != nil {
		t.Fatal(err)
	}
	const rate = 22050
	r, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		t.Fatal(err)
	}
	f := r.PCMFormat()
	if f.RateHz != rate || len(f.Layout) != 2 || f.Layout[0] != audio.FrontLeft || f.Layout[1] != audio.FrontRight ||
		f.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 32}) {
		t.Fatalf("format = %+v", f)
	}
	buf := audio.NewBuffer[int32](2, 1000)
	total, loud := 0, false
	for {
		n, err := r.ReadFrames(buf)
		for ch := range buf {
			for _, v := range buf[ch][:n] {
				loud = loud || v != 0
			}
		}
		total += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if total > 12*rate+3*rate {
			t.Fatal("did not end within the tail limit")
		}
	}
	if !loud {
		t.Error("rendered only silence")
	}
	if total < 3*rate/2 {
		t.Errorf("rendered %d frames, want at least the 1.5 s of notes", total)
	}
}

func TestReplayFloatFormat(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(buildSMF("Song", "c")))
	if err != nil {
		t.Fatal(err)
	}
	r, err := midi.NewReplay[float32](m, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := r.PCMFormat()
	if f.RateHz != 48000 || f.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		t.Fatalf("format = %+v", f)
	}
}

func TestNewSourceFormat(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(buildSMF("Song", "c")))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	f := src.PCMFormat()
	if f.RateHz != 48000 || f.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 32}) || len(f.Layout) != 2 {
		t.Fatalf("format = %+v", f)
	}
}

func TestContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data := buildSMF("Song", "c")
	if _, err := midi.Sequencer.Probe(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
		t.Errorf("Probe error = %v", err)
	}
	if _, err := midi.Sequencer.Load(ctx, bytes.NewReader(data), media.LoadOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Load error = %v", err)
	}
}

func TestReadFramesContextCanceled(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(buildSMF("Song", "c")))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	src, err := m.NewSource(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := src.ReadFrames(audio.NewBuffer[int32](2, 256)); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadFrames error = %v", err)
	}
}

// A song that ends on its first event must still render that event. The
// replay used to end before the queued note on reached the synth.
func TestReplaySingleNoteOn(t *testing.T) {
	file := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00\x04\x00\x90\x3C\x64")
	m, err := midi.Load(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	const rate = 22050
	r, err := midi.NewReplay[int32](m, rate)
	if err != nil {
		t.Fatal(err)
	}
	buf := audio.NewBuffer[int32](2, 1000)
	total, loud := 0, false
	for {
		n, err := r.ReadFrames(buf)
		for _, v := range buf[0][:n] {
			loud = loud || v != 0
		}
		total += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !loud {
		t.Fatalf("rendered %d frames of silence", total)
	}
}

// readSource reads src to the end.
func readSource[T audio.Sample](t *testing.T, src audio.Source[T]) audio.Buffer[T] {
	t.Helper()
	out := audio.NewBuffer[T](2, 0)
	buf := audio.NewBuffer[T](2, 1024)
	for {
		n, err := src.ReadFrames(buf)
		for ch := range buf {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The render keeps the synth's resolution to the output (C, maintainers'
// choice (#246)). The float source holds the mix unrounded, so it
// carries values between the 16-bit steps, and a reader rounds it once, to
// the depth it delivers: a 32-bit read equals the float mix times 2^31,
// rounded half away from zero (C, maintainers' choice (#246)) and
// clipped to the 32-bit range.
func TestRenderKeepsFullResolution(t *testing.T) {
	data := buildSMF("Song", "c")
	m, err := midi.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewFloatSource(context.Background(), 0, audio.Encoding{})
	if err != nil {
		t.Fatal(err)
	}
	if f := src.PCMFormat(); f.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		t.Fatalf("float source format = %+v", f)
	}
	mix := readSource(t, src)
	fine := 0
	for _, v := range mix[0] {
		if s := float64(v) * 32768; s != math.Round(s) {
			fine++
		}
	}
	if fine == 0 {
		t.Fatal("float render holds only 16-bit values")
	}

	floats, err := media.NewReader[float32](context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = floats.Close() }()
	gotFloat := readSource[float32](t, floats)
	if !reflect.DeepEqual(gotFloat, mix) {
		t.Fatal("float reader differs from the float render")
	}

	reader, err := media.NewReader[int32](context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	if f := reader.PCMFormat(); f.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 32}) {
		t.Fatalf("reader format = %+v", f)
	}
	got := readSource[int32](t, reader)
	if len(got[0]) != len(mix[0]) {
		t.Fatalf("reader gave %d frames, float source %d", len(got[0]), len(mix[0]))
	}
	for ch := range got {
		for i, v := range got[ch] {
			want := int32(max(min(math.Round(float64(mix[ch][i])*(1<<31)), math.MaxInt32), math.MinInt32))
			if v != want {
				t.Fatalf("channel %d frame %d = %d, want %d from %g", ch, i, v, want, mix[ch][i])
			}
		}
	}
}

// smfWith returns a format 0 file at 480 ticks per quarter note that selects
// program 40 on channel 1, sends reset, and plays middle C for 240 ticks.
func smfWith(reset []byte) []byte {
	trk := []byte{0, 0xC0, 40}
	trk = append(trk, reset...)
	trk = append(trk, 0, 0x90, 60, 100, 0x81, 0x70, 0x80, 60, 0, 0, 0xFF, 0x2F, 0)
	n := len(trk)
	head := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk")
	return append(append(head, byte(n>>24), byte(n>>16), byte(n>>8), byte(n)), trk...)
}

// A General MIDI System On split into an F0 packet and an F7 packet (SMF
// 1.0 "Sysex events", tag S) resets the synth as the whole message does:
// the note plays with program 0, not 40.
func TestSplitSysExResets(t *testing.T) {
	render := func(reset []byte) [2][]int32 {
		t.Helper()
		m, err := midi.Load(bytes.NewReader(smfWith(reset)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := midi.NewReplay[int32](m, 8000)
		if err != nil {
			t.Fatal(err)
		}
		return readAll(t, r, 512)
	}
	none := render(nil)
	whole := render([]byte{0, 0xF0, 5, 0x7E, 0x7F, 0x09, 0x01, 0xF7})
	split := render([]byte{0, 0xF0, 3, 0x7E, 0x7F, 0x09, 0, 0xF7, 2, 0x01, 0xF7})
	if reflect.DeepEqual(none, whole) {
		t.Fatal("the GM reset made no difference; the test cannot tell")
	}
	if !reflect.DeepEqual(split, whole) {
		t.Error("the split GM reset renders differently from the whole message")
	}
}

// An F7 escape transmits its bytes (SMF 1.0 "Sysex events", tag S): an
// escaped note on plays as the note on itself, and an escaped timing clock,
// which the synth has no use for, changes nothing and does not stop the
// replay.
func TestF7EscapeIsTransmitted(t *testing.T) {
	render := func(trk []byte) [2][]int32 {
		t.Helper()
		trk = append(trk, 0x81, 0x70, 0x80, 60, 0, 0, 0xFF, 0x2F, 0)
		n := len(trk)
		head := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk")
		m, err := midi.Load(bytes.NewReader(append(append(head, byte(n>>24), byte(n>>16), byte(n>>8), byte(n)), trk...)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := midi.NewReplay[int32](m, 8000)
		if err != nil {
			t.Fatal(err)
		}
		return readAll(t, r, 512)
	}
	plain := render([]byte{0, 0x90, 60, 100})
	if escaped := render([]byte{0, 0xF7, 3, 0x90, 60, 100}); !reflect.DeepEqual(escaped, plain) {
		t.Error("an escaped note on renders differently from the note on")
	}
	if clock := render([]byte{0, 0xF7, 1, 0xF8, 0, 0x90, 60, 100}); !reflect.DeepEqual(clock, plain) {
		t.Error("an escaped timing clock changed the render")
	}
}

// Malformed input matches both the synth/midi format sentinel and the shared
// media.ErrCorrupt (docs/compatibility.md), with one "midi:" prefix, and I/O
// errors match neither.
func TestLoadErrors(t *testing.T) {
	for _, in := range []string{"MThd\x00\x00\x00\x06\x00", "RIFF\x04\x00\x00\x00RMID"} {
		_, err := midi.Load(strings.NewReader(in))
		if !errors.Is(err, synthmidi.ErrFormat) || !errors.Is(err, media.ErrCorrupt) {
			t.Errorf("Load(%q) = %v, want ErrFormat and media.ErrCorrupt", in, err)
		}
		if err != nil && strings.Count(err.Error(), "midi:") != 1 {
			t.Errorf("Load(%q) = %q, want one midi: prefix", in, err)
		}
	}
	errDisk := errors.New("disk failure")
	_, err := midi.Load(io.MultiReader(strings.NewReader("MThd"), iotest.ErrReader(errDisk)))
	if !errors.Is(err, errDisk) || errors.Is(err, media.ErrCorrupt) {
		t.Errorf("Load with a failing reader = %v, want the read error and not ErrCorrupt", err)
	}
}

// The sequencer has no tracks to select, and its error names it.
func TestLoadRejectsTrackSelection(t *testing.T) {
	_, err := midi.Sequencer.Load(t.Context(), strings.NewReader("MThd"), media.LoadOptions{Track: 2, TrackSelected: true})
	if !errors.Is(err, media.ErrTrackSelectionUnsupported) || !strings.Contains(err.Error(), midi.Name) {
		t.Errorf("Load with a track = %v, want ErrTrackSelectionUnsupported naming %s", err, midi.Name)
	}
}
