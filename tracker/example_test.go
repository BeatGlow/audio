package tracker_test

import (
	"fmt"
	"time"

	"github.com/BeatGlow/audio/pcm"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

func ExampleNewSongPlayer() {
	check := func(err error) {
		if err != nil {
			panic(err)
		}
	}

	song, err := tracker.NewSong[float64](1, tracker.Timing{BPM: 120, RowsPerBeat: 4, TicksPerRow: 4})
	check(err)
	instrument, err := song.AddInstrument(synth.Sine[float64]{})
	check(err)
	pattern, err := song.AddPattern(2)
	check(err)
	check(song.SetOrder([]tracker.PatternID{pattern}))
	check(song.SetCell(pattern, 0, 0, tracker.Cell{Action: tracker.NoteTrigger, Instrument: instrument, Key: 69, Gain: new(.2)}))
	check(song.SetRowTiming(pattern, 1, tracker.Timing{BPM: 150, RowsPerBeat: 4, TicksPerRow: 4}))
	check(song.SetCell(pattern, 1, 0, tracker.Cell{
		Effects: []tracker.EffectSpec{tracker.PitchSlide{SemitonesPerTick: .5}},
	}))

	format := pcm.Format{RateHz: 48000, Layout: pcm.ChannelLayout{pcm.Mono},
		Encoding: pcm.Encoding{Kind: pcm.FloatPCM, Bits: 64}}
	preview, err := song.PreviewInstrument(instrument, format)
	check(err)
	check(preview.Schedule(synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchHz, Value: 440}, .2, 0)))
	_, err = preview.ReadFrames(pcm.Buffer[float64]{make([]float64, 240)})
	check(err)

	player, err := tracker.NewSongPlayer(song, format)
	check(err)
	var source pcm.Source[float64] = player
	actual, err := player.SeekTime(150 * time.Millisecond)
	check(err)
	buffer := pcm.Buffer[float64]{make([]float64, player.PreferredBlockFrames())}
	n, err := source.ReadFrames(buffer)
	check(err)
	fmt.Printf("%s, %d frames, row %d\n", actual, n, player.Position().Row)
	check(player.Restart())
	fmt.Printf("restart row %d\n", player.Position().Row)

	// Output:
	// 150ms, 256 frames, row 1
	// restart row 0
}
