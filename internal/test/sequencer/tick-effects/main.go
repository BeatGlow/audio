// Command tick-effects plays a small sequencer replay.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const introDuration = 800 * time.Millisecond
const passDuration = 12560 * time.Millisecond

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	sample := flag.String("sample", "", "use a mono or stereo file for the opening melody")
	root := flag.Float64("root-hz", 220, "root frequency in Hertz for -sample")
	trace := flag.Bool("trace", false, "print sequencer rows and frame positions")
	repeat := flag.Bool("repeat", false, "play one additional sequencer pass")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := demoplay.Run(ctx, *out, func(format audio.Format) (audio.Source[float32], int, error) {
		var log io.Writer
		if *trace {
			log = os.Stdout
		}
		passes := 1
		if *repeat {
			passes++
		}
		return arrange(ctx, format, *sample, *root, log, passes)
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func arrange(
	ctx context.Context, format audio.Format, path string, root float64, log io.Writer, passes int,
) (audio.Source[float32], int, error) {
	bank, err := makeInstruments(ctx, path, root)
	if err != nil {
		return nil, 0, err
	}
	intro, err := synth.NewScore(format, introDuration,
		synth.Track[float32]{
			Instrument: bank[instIntroLead],
			Notes: []synth.Note{
				{
					Duration:    175 * time.Millisecond,
					FrequencyHz: keyHz(60),
					Gain:        .14,
				}, synth.Silence(25 * time.Millisecond),
				{
					Duration:    175 * time.Millisecond,
					FrequencyHz: keyHz(62),
					Gain:        .14,
				}, synth.Silence(25 * time.Millisecond),
				{
					Duration:    175 * time.Millisecond,
					FrequencyHz: keyHz(64),
					Gain:        .14,
				}, synth.Silence(25 * time.Millisecond),
			},
		},
		synth.Track[float32]{
			Instrument: bank[instBed],
			Notes: []synth.Note{
				{
					Duration:    620 * time.Millisecond,
					FrequencyHz: 98,
					Gain:        .14,
				}, synth.Silence(180 * time.Millisecond),
			},
		},
	)
	if err != nil {
		return nil, 0, err
	}
	rows := make([]int, len(order))
	for i, index := range order {
		rows[i] = len(patterns[index])
	}
	player, err := sequencer.NewReplayPlayer(format, &melodyReplay{log: log}, sequencer.ReplayConfig[float32]{
		Channels:    3,
		OrderRows:   rows,
		Instruments: bank,
		VoiceLimit:  8,
		RepeatCount: passes - 1,
		InitialTiming: sequencer.TickTiming{
			SecondsPerTick: .1,
			TicksPerRow:    4,
		},
	})
	if err != nil {
		return nil, 0, err
	}
	if log != nil {
		if err := player.Restart(); err != nil {
			return nil, 0, err
		}
		if _, err := fmt.Fprintf(
			log,
			"restart %+v at %d Hz; sequencer passes %d\n",
			player.Position(),
			format.RateHz,
			passes,
		); err != nil {
			return nil, 0, err
		}
	}
	frames, ok := audio.FrameAt(introDuration+time.Duration(passes)*passDuration, format.RateHz)
	if !ok {
		return nil, 0, errors.New("demo frame count is out of range")
	}
	return demoplay.Join(format, intro, player), int(frames), nil
}
