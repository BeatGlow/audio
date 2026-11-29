// Command scheduled-sine plays or renders a short phrase with timed controls.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/synth"
)

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := demoplay.Run(ctx, *out, phrase); err != nil {
		stop()
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func phrase(format audio.Format) (audio.Source[float32], int, error) {
	voice, err := (synth.Sine[float32]{}).NewVoice(format)
	if err != nil {
		return nil, 0, err
	}
	at := func(ms int64) int64 { return ms * int64(format.RateHz) / 1000 }
	note := func(ms int64, hz float64) synth.VoiceEvent {
		return synth.TriggerAt(at(ms), synth.Pitch{
			Kind:  synth.PitchHz,
			Value: hz,
		}, 0.2, 0)
	}
	for _, event := range []synth.VoiceEvent{
		synth.SetPanAt(at(31), -0.65),
		note(31, 440),
		synth.FadeAt(at(312), at(8)),
		synth.ReleaseAt(at(320)),
		synth.SetPanAt(at(370), 0.65),
		note(370, 554.365),
		synth.FadeAt(at(647), at(8)),
		synth.ReleaseAt(at(655)),
		synth.SetPanAt(at(705), 0),
		note(705, 659.255),
		synth.FadeAt(at(950), at(110)),
	} {
		if err := voice.Schedule(event); err != nil {
			return nil, 0, err
		}
	}
	return voice, int(at(1140)), nil
}
