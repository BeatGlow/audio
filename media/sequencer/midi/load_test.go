package midi_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/midi"
	"github.com/BeatGlow/audio/synth/sf2"
)

// heldNote is a format 0 file with one note on and no note off, so the
// render lasts as long as the tail allows.
var heldNote = []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00\x04\x00\x90\x3C\x64")

// Options given to Load apply to the sources and replays of the module, and
// NewReplay options apply on top of them.
func TestLoadStoresOptions(t *testing.T) {
	const rate = 4000
	m, err := midi.Load(bytes.NewReader(heldNote), midi.WithTail(500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(t.Context(), rate)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(readAll(t, src, 1000)[0]); got != rate/2 {
		t.Errorf("source rendered %d frames, want %d (the 0.5 s tail of Load)", got, rate/2)
	}
	r, err := midi.NewReplay[int32](m, rate, midi.WithTail(250*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(readAll(t, r, 1000)[0]); got != rate/4 {
		t.Errorf("replay rendered %d frames, want %d (the 0.25 s tail of NewReplay)", got, rate/4)
	}
}

// A bank given to Load renders the same as the bank given to NewReplay.
func TestLoadWithBank(t *testing.T) {
	const rate = 8000
	song, err := os.ReadFile("../../../testdata/midi/scale-format0.mid")
	if err != nil {
		t.Fatal(err)
	}
	bankFile, err := os.Open("../../../testdata/sf2/tones.sf2")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bankFile.Close() }()
	bank, err := sf2.Load(bankFile)
	if err != nil {
		t.Fatal(err)
	}
	render := func(load, replay []midi.Option) [2][]int32 {
		t.Helper()
		m, err := midi.Load(bytes.NewReader(song), load...)
		if err != nil {
			t.Fatal(err)
		}
		r, err := midi.NewReplay[int32](m, rate, replay...)
		if err != nil {
			t.Fatal(err)
		}
		return readAll(t, r, 4096)
	}
	want := render(nil, []midi.Option{midi.WithBank(bank)})
	got := render([]midi.Option{midi.WithBank(bank)}, nil)
	if !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
		t.Error("Load(WithBank) renders differently from NewReplay(WithBank)")
	}
	if def := render(nil, nil); slices.Equal(def[0], want[0]) {
		t.Error("the bank renders the same as the default bank")
	}
}

// A closed source refuses reads and seeks, as the sources of the other
// sequencers do.
func TestSourceClose(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(heldNote))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(t.Context(), 4000)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := src.(io.Closer)
	if !ok {
		t.Fatal("source has no Close")
	}
	format := src.PCMFormat()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := src.ReadFrames(audio.NewBuffer[int32](2, 16)); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("ReadFrames after Close = %v, want io.ErrClosedPipe", err)
	}
	if err := src.(audio.FrameSeeker).SeekFrame(0); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("SeekFrame after Close = %v, want io.ErrClosedPipe", err)
	}
	if got := src.PCMFormat(); !got.Equal(format) {
		t.Errorf("PCMFormat after Close = %+v, want %+v", got, format)
	}
}

// A nil module, or one without a file, has no metadata.
func TestMetadataNilModule(t *testing.T) {
	var nilModule *midi.Module
	for _, m := range []*midi.Module{nilModule, {}} {
		if got := m.Metadata(); len(got.SourceTags()) != 0 {
			t.Errorf("Metadata of %#v = %+v, want empty", m, got)
		}
	}
}

// A rate the replay cannot run at falls back to 48 kHz, as for the other
// sequencers (media/sequencer package doc).
func TestNewSourceRateFallback(t *testing.T) {
	m, err := midi.Load(bytes.NewReader(heldNote), midi.WithTail(10*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{0, -44100} {
		src, err := m.NewSource(t.Context(), rate)
		if err != nil {
			t.Fatalf("NewSource(%d): %v", rate, err)
		}
		if got := src.PCMFormat().RateHz; got != 48000 {
			t.Errorf("NewSource(%d) renders at %d Hz, want 48000", rate, got)
		}
	}
}
