// Command tick-effects plays or renders a small in-Go tracker replay.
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
	"github.com/BeatGlow/audio/internal/pcmformat"
	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

const introDuration = 800 * time.Millisecond
const passDuration = 12560 * time.Millisecond

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	sample := flag.String("sample", "", "use a mono or stereo file for the opening melody")
	root := flag.Float64("root-hz", 220, "root frequency in Hertz for -sample")
	trace := flag.Bool("trace", false, "print tracker rows and frame positions")
	repeat := flag.Bool("repeat", false, "play one additional tracker pass")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := demoplay.Run(ctx, *out, func(format audio.PCMFormat) (audio.Source[float32], int, error) {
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
	ctx context.Context, format audio.PCMFormat, path string, root float64, log io.Writer, passes int,
) (audio.Source[float32], int, error) {
	bank, err := makeInstruments(ctx, path, root)
	if err != nil {
		return nil, 0, err
	}
	intro, err := synth.NewSequencer(format, introDuration,
		synth.Track[float32]{Instrument: bank[instIntroLead], Notes: []synth.Note{
			{Duration: 175 * time.Millisecond, FrequencyHz: keyHz(60), Gain: .14}, synth.Silence(25 * time.Millisecond),
			{Duration: 175 * time.Millisecond, FrequencyHz: keyHz(62), Gain: .14}, synth.Silence(25 * time.Millisecond),
			{Duration: 175 * time.Millisecond, FrequencyHz: keyHz(64), Gain: .14}, synth.Silence(25 * time.Millisecond),
		}},
		synth.Track[float32]{Instrument: bank[instBed], Notes: []synth.Note{
			{Duration: 620 * time.Millisecond, FrequencyHz: 98, Gain: .14}, synth.Silence(180 * time.Millisecond),
		}},
	)
	if err != nil {
		return nil, 0, err
	}
	rows := make([]int, len(order))
	for i, index := range order {
		rows[i] = len(patterns[index])
	}
	player, err := tracker.NewReplayPlayer(format, &melodyReplay{log: log}, tracker.ReplayConfig[float32]{
		Channels: 3, OrderRows: rows, Instruments: bank, VoiceLimit: 8, RepeatCount: passes - 1,
		InitialTiming: tracker.TickTiming{SecondsPerTick: .1, TicksPerRow: 4},
	})
	if err != nil {
		return nil, 0, err
	}
	if log != nil {
		if err := player.Restart(); err != nil {
			return nil, 0, err
		}
		if _, err := fmt.Fprintf(log, "restart %+v at %d Hz; tracker passes %d\n", player.Position(), format.RateHz, passes); err != nil {
			return nil, 0, err
		}
	}
	frames, ok := pcmformat.FrameAt(introDuration+time.Duration(passes)*passDuration, format.RateHz)
	if !ok {
		return nil, 0, errors.New("demo frame count is out of range")
	}
	return &playlist{format: format.Clone(), parts: []audio.Source[float32]{intro, player}}, int(frames), nil
}

type playlist struct {
	format audio.PCMFormat
	parts  []audio.Source[float32]
	view   [2][]float32
}

func (p *playlist) PCMFormat() audio.PCMFormat { return p.format.Clone() }

func (p *playlist) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	if len(dst) != len(p.format.Layout) || len(dst) > len(p.view) {
		return 0, audio.ErrPCMFormat
	}
	total, written := dst.Samples(), 0
	for written < total && len(p.parts) > 0 {
		for ch, plane := range dst {
			p.view[ch] = plane[written:total:total]
		}
		n, err := p.parts[0].ReadFrames(p.view[:len(dst)])
		written += n
		switch {
		case errors.Is(err, io.EOF):
			p.parts[0] = nil
			p.parts = p.parts[1:]
		case err != nil:
			return written, err
		case n == 0:
			return written, io.ErrNoProgress
		}
	}
	if len(p.parts) == 0 {
		return written, io.EOF
	}
	return written, nil
}
