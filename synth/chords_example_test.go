package synth_test

import (
	"context"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/synth"
)

func ExampleNewScore_threeChords() {
	ctx := context.Background()
	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// Synthesize int16 PCM at the device's rate and channel layout.
	format, err := device.Configure(audio.Format{
		RateHz: 48000,
		Layout: audio.StereoLayout,
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 16,
		},
	})
	if err != nil {
		panic(err)
	}

	const chordLength = 500 * time.Millisecond
	chords := [][3]float64{
		{261.63, 329.63, 392.00}, // C major: C4, E4, G4.
		{349.23, 440.00, 523.25}, // F major: F4, A4, C5.
		{392.00, 493.88, 587.33}, // G major: G4, B4, D5.
	}

	// Each track plays one note from each chord. The tracks share a start time.
	var tracks [3]synth.Track[int16]
	for voice := range tracks {
		tracks[voice].Instrument = synth.Sine[int16]{}
		for _, chord := range chords {
			tracks[voice].Notes = append(tracks[voice].Notes, synth.Note{
				Duration:    chordLength,
				FrequencyHz: chord[voice],
				Gain:        0.2,
			})
		}
	}
	duration := time.Duration(len(chords)) * chordLength
	score, err := synth.NewScore(format, duration, tracks[:]...)
	if err != nil {
		panic(err)
	}

	// Connect plays int16 as it is when the device accepts it and converts
	// otherwise.
	source, sink, err := driver.Connect[int16](device, score)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, source)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(ctx); err != nil {
		panic(err)
	}
	if err := device.Drain(); err != nil {
		panic(err)
	}
}
