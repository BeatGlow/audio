package sequencer_test

import (
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

type countingSpec struct {
	creates *atomic.Int32
	fail    *atomic.Bool
}

var errFactory = errors.New("test effect factory failure")

func (s countingSpec) NewEffect() (sequencer.Effect, error) {
	if s.creates != nil {
		s.creates.Add(1)
	}
	if s.fail != nil && s.fail.Load() {
		return nil, errFactory
	}
	return &countingGain{}, nil
}

type countingGain struct{ visits int }

func (e *countingGain) Apply(ctx *sequencer.TickContext) error {
	if ctx.Tick() != 0 {
		return nil
	}
	e.visits++
	channel, ok := ctx.Channel()
	if !ok {
		return errors.New("missing authored channel")
	}
	voice, ok := ctx.ForegroundVoice(channel)
	if !ok {
		return errors.New("authored note must be active when the effect runs")
	}
	return ctx.Emit(voice, synth.SetGainAt(ctx.Frame(), 1-float64(e.visits)/4))
}

func TestAuthoredEffectsKeepIndependentSlotsAndPlayersThroughRestart(t *testing.T) {
	song, id, pattern := testSong(t, 2)
	var calls atomic.Int32
	spec := countingSpec{creates: &calls}
	for row := range 2 {
		edit(t, song.SetCell(pattern, row, 0, sequencer.Cell{
			Action:     sequencer.NoteTrigger,
			Key:        69,
			Instrument: id,
			Effects:    []sequencer.EffectSpec{spec},
		}))
	}
	edit(t, song.SetOrder([]sequencer.PatternID{pattern, pattern}))
	a, err := sequencer.NewSongPlayer(song, sequencerFormat(8))
	edit(t, err)
	b, err := sequencer.NewSongPlayer(song, sequencerFormat(8))
	edit(t, err)
	if calls.Load() != 4 {
		t.Fatalf("created %d effects, want two slots per player", calls.Load())
	}

	for _, want := range []float64{.75, .75, .5} {
		checkRow(t, a, want, false)
		checkRow(t, b, want, false)
	}
	edit(t, a.Restart())
	if a.Position() != (sequencer.Position{}) || calls.Load() != 6 {
		t.Fatalf("restart got position %+v and %d factories", a.Position(), calls.Load())
	}
	checkRow(t, a, .75, false)
	checkRow(t, b, .5, true)
	for i, want := range []float64{.75, .5, .5} {
		checkRow(t, a, want, i == 2)
	}
}

func TestAuthoredSnapshotCopiesCellOrderAndTiming(t *testing.T) {
	song, id, pattern := testSong(t, 2)
	gain := .5
	effects := []sequencer.EffectSpec{sequencer.Volume{Gain: .75}}
	edit(t, song.SetCell(pattern, 0, 0, sequencer.Cell{
		Action:     sequencer.NoteTrigger,
		Key:        69,
		Instrument: id,
		Gain:       &gain,
		Effects:    effects,
	}))
	gain = 0
	effects[0] = nil
	cell, err := song.Cell(pattern, 0, 0)
	edit(t, err)
	if *cell.Gain != .5 || cell.Effects[0] == nil {
		t.Fatalf("SetCell kept the caller's pointers: %+v", cell)
	}
	*cell.Gain = 1
	cell.Effects[0] = nil
	order := []sequencer.PatternID{pattern}
	edit(t, song.SetOrder(order))
	order[0] = 0
	edit(t, song.SetCell(pattern, 1, 0, sequencer.Cell{
		Action: sequencer.NoteTrigger,
		Key:    69,
	}))
	edit(t, song.SetRowTiming(pattern, 1, sequencer.Timing{
		BPM:         60,
		RowsPerBeat: 2,
		TicksPerRow: 1,
	}))

	player, err := sequencer.NewSongPlayer(song, sequencerFormat(8))
	edit(t, err)
	edit(t, song.SetOrder(nil))
	edit(t, song.SetRowTiming(pattern, 1, sequencer.Timing{
		BPM:         120,
		RowsPerBeat: 2,
		TicksPerRow: 1,
	}))
	edit(t, song.SetCell(pattern, 0, 0, sequencer.Cell{}))

	got := renderSequencer(t, player, 3)
	if !slices.Equal(got, []float64{.75, .75, .75, .75, .75, .75}) {
		t.Fatalf("player snapshot changed with song edits: %v", got)
	}
	empty, err := sequencer.NewSongPlayer(song, sequencerFormat(8))
	edit(t, err)
	if n, err := empty.ReadFrames(nil); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("edited empty song read %d with %v", n, err)
	}
}

func TestAuthoredEffectResetReportsTheSlotAndRecovers(t *testing.T) {
	song, id, pattern := testSong(t, 1)
	var fail atomic.Bool
	var calls atomic.Int32
	edit(t, song.SetOrder([]sequencer.PatternID{pattern, pattern}))
	edit(t, song.SetCell(pattern, 0, 0, sequencer.Cell{
		Action:     sequencer.NoteTrigger,
		Key:        69,
		Instrument: id,
		Effects:    []sequencer.EffectSpec{countingSpec{creates: &calls}, countingSpec{fail: &fail}},
	}))
	fail.Store(true)
	if _, err := sequencer.NewSongPlayer(song, sequencerFormat(8)); !errors.Is(err, errFactory) || !strings.Contains(err.Error(), "pattern 1 row 0 channel 0 effect 1") {
		t.Fatalf("creation returned %v", err)
	}
	fail.Store(false)
	player, err := sequencer.NewSongPlayer(song, sequencerFormat(8))
	edit(t, err)
	checkRow(t, player, .75, false)
	fail.Store(true)
	if err := player.Restart(); !errors.Is(err, errFactory) || !strings.Contains(err.Error(), "effect 1") {
		t.Fatalf("restart returned %v", err)
	}
	if n, err := player.ReadFrames(audio.Buffer[float64]{make([]float64, 2)}); n != 0 || !errors.Is(err, errFactory) {
		t.Fatalf("failed reset exposed partial state: %d, %v", n, err)
	}
	fail.Store(false)
	edit(t, player.Restart())
	checkRow(t, player, .75, false)
	checkRow(t, player, .5, true)
	if calls.Load() != 4 {
		t.Fatalf("first slot constructed %d times; want four attempted resets", calls.Load())
	}
}

func TestAuthoredBuiltInsDelaySlideAndRetriggerAtTheirTicks(t *testing.T) {
	format := sequencerFormat(8)
	clip, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
		Samples: audio.Buffer[float64]{{0, .125, .25, .375, .5, .625, .75, .875, 1}},
		Format:  format,
		RootHz:  440,
	})
	edit(t, err)
	song, err := sequencer.NewSong[float64](1, sequencer.Timing{
		BPM:         60,
		RowsPerBeat: 1,
		TicksPerRow: 4,
	})
	edit(t, err)
	id, err := song.AddInstrument(clip)
	edit(t, err)
	pattern, err := song.AddPattern(2)
	edit(t, err)
	edit(t, song.SetOrder([]sequencer.PatternID{pattern}))
	edit(t, song.SetCell(pattern, 0, 0, sequencer.Cell{
		Action:     sequencer.NoteTrigger,
		Instrument: id,
		Key:        69,
		Effects: []sequencer.EffectSpec{
			sequencer.Volume{Gain: .5}, sequencer.Volume{Gain: .25}, sequencer.NoteDelay{Ticks: 1},
			sequencer.PitchSlide{SemitonesPerTick: 12}, sequencer.Retrigger{Every: 3},
		},
	}))
	edit(t, song.SetCell(pattern, 1, 0, sequencer.Cell{Action: sequencer.NoteCut}))
	player, err := sequencer.NewSongPlayer(song, format)
	edit(t, err)
	got := renderSequencer(t, player, 3)
	want := []float64{0, 0, 0, .03125, .0625, .125, 0, .125, 0, 0, 0, 0, 0, 0, 0, 0}
	if !slices.Equal(got, want) {
		t.Fatalf("built-in effect PCM %v, want %v", got, want)
	}
}

func TestAuthoredPreviewAndSilentGainKeepTheirMeaning(t *testing.T) {
	song, id, pattern := testSong(t, 3)
	format := sequencerFormat(8)
	preview, err := song.PreviewInstrument(id, format)
	edit(t, err)
	edit(t, preview.Schedule(synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 440,
	}, .5, 0)))
	edit(t, preview.Schedule(synth.ReleaseAt(1)))
	clip := make([]float64, 2)
	if n, err := preview.ReadFrames(audio.Buffer[float64]{clip}); n != 2 || err != nil || !slices.Equal(clip, []float64{.5, 0}) {
		t.Fatalf("preview read %d with %v and PCM %v", n, err, clip)
	}
	gain := 0.0
	edit(t, song.SetOrder([]sequencer.PatternID{pattern}))
	edit(
		t,
		song.SetCell(
			pattern,
			0,
			0,
			sequencer.Cell{
				Action:     sequencer.NoteTrigger,
				Instrument: id,
				Key:        69,
				Gain:       &gain,
			},
		),
	)
	edit(t, song.SetCell(pattern, 1, 0, sequencer.Cell{
		Action: sequencer.NoteTrigger,
		Key:    69,
	}))
	gain = .5
	edit(t, song.SetCell(pattern, 2, 0, sequencer.Cell{Gain: &gain}))
	player, err := sequencer.NewSongPlayer(song, format)
	edit(t, err)
	if got := renderSequencer(t, player, 6); !slices.Equal(got, []float64{0, 0, 0, 0, .5, .5}) {
		t.Fatalf("zero gain did not carry independently of the preview: %v", got)
	}
}

func TestAuthoredValidationRejectsInvalidReferencesAndTiming(t *testing.T) {
	song, id, pattern := testSong(t, 1)
	if err := song.SetOrder([]sequencer.PatternID{pattern + 1}); err == nil {
		t.Fatal("accepted an unknown order reference")
	}
	edit(t, song.SetOrder([]sequencer.PatternID{pattern}))
	if err := song.SetCell(pattern, 1, 0, sequencer.Cell{}); err == nil {
		t.Fatal("accepted a nonexistent row")
	}
	if err := song.SetCell(pattern, 0, 0, sequencer.Cell{Instrument: id + 1}); err == nil {
		t.Fatal("accepted an unknown instrument")
	}
	edit(t, song.SetCell(pattern, 0, 0, sequencer.Cell{
		Action: sequencer.NoteTrigger,
		Key:    69,
	}))
	if _, err := sequencer.NewSongPlayer(song, sequencerFormat(8)); err == nil {
		t.Fatal("compiled a note with no instrument")
	}
	edit(
		t,
		song.SetCell(pattern, 0, 0, sequencer.Cell{
			Action:     sequencer.NoteTrigger,
			Instrument: id,
			Key:        69,
		}),
	)
	edit(t, song.SetRowTiming(pattern, 0, sequencer.Timing{
		BPM:         120,
		RowsPerBeat: 8,
		TicksPerRow: 8,
	}))
	if _, err := sequencer.NewSongPlayer(song, sequencerFormat(8)); err == nil {
		t.Fatal("compiled timing below one output frame")
	}
}

func TestScientificNoteNamesRoundTrip(t *testing.T) {
	for key := range 128 {
		name, err := sequencer.FormatNoteName(uint8(key))
		edit(t, err)
		parsed, err := sequencer.ParseNoteName(name)
		if err != nil || int(parsed) != key {
			t.Fatalf("key %d -> %q -> %d (%v)", key, name, parsed, err)
		}
	}
	for name, want := range map[string]uint8{"A4": 69, "Bb4": 70, "c#4": 61, "C-1": 0} {
		key, err := sequencer.ParseNoteName(name)
		if err != nil || key != want {
			t.Fatalf("%q => %d (%v), want %d", name, key, err, want)
		}
	}
	hz, err := sequencer.KeyToFrequency(69)
	if err != nil || hz != 440 {
		t.Fatalf("A4 = %g Hz, %v", hz, err)
	}
	for _, bad := range []string{"", "C", "H4", "C#", "A9999", "A-3", "G#9"} {
		if _, err := sequencer.ParseNoteName(bad); err == nil {
			t.Fatalf("parsed invalid note %q", bad)
		}
	}
}

func testSong(t *testing.T, rows int) (*sequencer.Song[float64], sequencer.InstrumentID, sequencer.PatternID) {
	t.Helper()
	song, err := sequencer.NewSong[float64](1, sequencer.Timing{
		BPM:         120,
		RowsPerBeat: 2,
		TicksPerRow: 1,
	})
	edit(t, err)
	id, err := song.AddInstrument(constantInstrument(t, 1, nil))
	edit(t, err)
	pattern, err := song.AddPattern(rows)
	edit(t, err)
	return song, id, pattern
}

func edit(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkRow(t *testing.T, player *sequencer.Player[float64], want float64, end bool) {
	t.Helper()
	block := make([]float64, 2)
	n, err := player.ReadFrames(audio.Buffer[float64]{block})
	if n != 2 || end != errors.Is(err, io.EOF) || (!end && err != nil) || !slices.Equal(block, []float64{want, want}) {
		t.Fatalf("row read %d with %v and PCM %v; want %g, EOF %t", n, err, block, want, end)
	}
}
