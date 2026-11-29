// Command multitrack-score plays or renders a short sequenced arrangement.
package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/synth"
)

const (
	beat          = 350 * time.Millisecond
	bar           = 4 * beat
	scoreDuration = 8*bar + 240*time.Millisecond
	clipRate      = 12000
)

type scoreNote struct{ key, beats int }

var melody = [][]scoreNote{
	{{
		64,
		1,
	}, {
		64,
		1,
	}, {
		65,
		1,
	}, {
		67,
		1,
	}},
	{{
		67,
		1,
	}, {
		65,
		1,
	}, {
		64,
		1,
	}, {
		62,
		1,
	}},
	{{
		60,
		1,
	}, {
		60,
		1,
	}, {
		62,
		1,
	}, {
		64,
		1,
	}},
	{{
		64,
		1,
	}, {
		62,
		1,
	}, {
		62,
		2,
	}},
	{{
		64,
		1,
	}, {
		64,
		1,
	}, {
		65,
		1,
	}, {
		67,
		1,
	}},
	{{
		67,
		1,
	}, {
		65,
		1,
	}, {
		64,
		1,
	}, {
		62,
		1,
	}},
	{{
		60,
		1,
	}, {
		60,
		1,
	}, {
		62,
		1,
	}, {
		64,
		1,
	}},
	{{
		62,
		1,
	}, {
		60,
		1,
	}, {
		60,
		2,
	}},
}

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	sample := flag.String("sample", "", "load a mono or stereo clip for the opening melody")
	root := flag.Float64("root-hz", 220, "root frequency in Hertz for -sample")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := demoplay.Run(ctx, *out, func(format audio.Format) (audio.Source[float32], int, error) {
		return newScore(ctx, format, *sample, *root)
	})
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newScore(
	ctx context.Context, format audio.Format, samplePath string, root float64,
) (audio.Source[float32], int, error) {
	lead, err := leadInstruments(ctx, format, samplePath, root)
	if err != nil {
		return nil, 0, err
	}
	kicks, err := demoplay.Kicks()
	if err != nil {
		return nil, 0, err
	}
	tracks := make([]synth.Track[float32], 0, len(melody)+4)
	var bass, kicks808, kicks909 []synth.Note
	for i, phrase := range melody {
		pause := 48 * time.Millisecond
		if i == 2 {
			pause = 205 * time.Millisecond
		}
		if i >= 6 {
			pause = 120 * time.Millisecond
		}
		notes := []synth.Note{synth.Silence(time.Duration(i) * bar)}
		for _, note := range phrase {
			notes = append(notes, synth.Note{
				Duration:    time.Duration(note.beats)*beat - pause,
				FrequencyHz: keyHz(note.key),
				Gain:        .74,
			}, synth.Silence(pause))
		}
		tracks = append(tracks, synth.Track[float32]{
			Instrument: lead[i],
			Notes:      notes,
		})

		bass = append(bass, synth.Note{
			Duration:    bar - 22*time.Millisecond,
			FrequencyHz: keyHz(48),
			Gain:        .028,
		},
			synth.Silence(22*time.Millisecond))
		if i/2%2 == 0 {
			kicks808 = append(kicks808, drumBar(49, .34)...)
			kicks909 = append(kicks909, synth.Silence(bar))
		} else {
			kicks909 = append(kicks909, drumBar(59, .33)...)
			kicks808 = append(kicks808, synth.Silence(bar))
		}
	}

	bassVoice := preparedInstrument{instrument: synth.Sine[float32]{}}
	for i := range melody {
		first := time.Duration(i) * bar
		root := keyHz(48)
		rate := float64(format.RateHz)
		retrigger := frameAt(first, format) + int64(math.Round(math.Round(float64(frameAt(beat, format))*root/rate)*rate/root))
		bassVoice.events = append(bassVoice.events,
			synth.SetPanAt(frameAt(first, format), -.2),
			synth.RetriggerAt(retrigger, 0, false),
			synth.SetGainAt(retrigger, .037),
			synth.SetPitchAt(frameAt(first+2*beat, format), synth.Pitch{
				Kind:  synth.PitchHz,
				Value: keyHz(43),
			}),
			synth.FadeAt(frameAt(first+bar-108*time.Millisecond, format), frameAt(85*time.Millisecond, format)),
			synth.CutAt(frameAt(first+bar-22*time.Millisecond, format)-1),
		)
	}
	bed, err := toneBed(format)
	if err != nil {
		return nil, 0, err
	}
	tracks = append(tracks,
		synth.Track[float32]{
			Instrument: bassVoice,
			Notes:      bass,
		},
		synth.Track[float32]{
			Instrument: bed,
			Notes: []synth.Note{
				synth.Silence(5 * bar), {
					Duration:    3 * bar,
					FrequencyHz: 98,
					Gain:        .04,
				},
			},
		},
		synth.Track[float32]{
			Instrument: preparedInstrument{
				instrument: kicks[0],
				stepRate:   clipRate,
				root:       49,
			},
			Notes: kicks808,
		},
		synth.Track[float32]{
			Instrument: preparedInstrument{
				instrument: kicks[1],
				stepRate:   clipRate,
				root:       59,
				ticks:      kickTicks(),
			},
			Notes: kicks909,
		},
	)

	seq, err := synth.NewSequencer(format, scoreDuration, tracks...)
	if err != nil {
		return nil, 0, err
	}
	return seq, int(frameAt(scoreDuration, format)), nil
}

func drumBar(hz, gain float64) []synth.Note {
	return []synth.Note{
		{
			Duration:    2 * beat,
			FrequencyHz: hz,
			Gain:        gain,
		},
		{
			Duration:    2 * beat,
			FrequencyHz: hz,
			Gain:        .75 * gain,
		},
	}
}

func kickTicks() []time.Duration {
	var boundaries []time.Duration
	for at := time.Duration(0); at <= 8*bar; at += 35 * time.Millisecond {
		boundaries = append(boundaries, at)
	}
	return boundaries
}

func keyHz(key int) float64 { return 440 * math.Exp2(float64(key-69)/12) }

func frameAt(at time.Duration, format audio.Format) int64 {
	frame, _ := audio.FrameAt(at, format.RateHz)
	return frame
}
