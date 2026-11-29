package synth_test

import (
	"context"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/synth"
)

func ExampleNewSequencer_threeChords() {
	ctx := context.Background()
	device, err := driver.OpenPlayback(ctx, 48000, 2)
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// Synthesize int16 PCM at the device's rate and channel layout.
	output := device.PCMFormat()
	format := output
	format.Encoding = audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: 16,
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
	score, err := synth.NewSequencer(format, duration, tracks[:]...)
	if err != nil {
		panic(err)
	}

	// The default output accepts float32 PCM.
	source, err := audio.ConvertSource[float32](score, output.Encoding)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(device, source)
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
