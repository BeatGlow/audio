package synth_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

func ExampleNewSequencer_threeChords() {
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 16,
		},
	}
	const chordLength = 500 * time.Millisecond
	chords := [][3]float64{
		{261.63, 329.63, 392.00}, // C major: C4, E4, G4.
		{349.23, 440.00, 523.25}, // F major: F4, A4, C5.
		{392.00, 493.88, 587.33}, // G major: G4, B4, D5.
	}

	// Each track has one voice. Start all three tracks together so the
	// notes within each chord sound at the same time.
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

	// Run the score into a raw PCM sink so no audio device is required.
	// On Linux, alsa.OpenPlayback[int16] can provide a device sink. Use
	// its negotiated format to build the score and drain it after playback.
	var pcm bytes.Buffer
	sink, err := audio.NewRawSink[int16](&pcm, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, score)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(context.Background()); err != nil {
		panic(err)
	}

	// Mono signed 16-bit PCM stores one two-byte sample in each frame.
	fmt.Printf("%d chords, %d mono int16 frames\n", len(chords), pcm.Len()/2)

	// Output: 3 chords, 72000 mono int16 frames
}
