//go:build ignore

// Render one archival NoiseTracker module and write its trace and PCM digest.
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

type trace struct {
	*mod.Replay[int16]
	ticks int
}

func (t *trace) StepTick(ctx *sequencer.TickContext) error {
	if err := t.Replay.StepTick(ctx); err != nil {
		return err
	}
	position := ctx.Position()
	speed, _ := t.ClockState()
	fmt.Printf("%d,%d,%d,%d,%d,%d", t.ticks, position.Order, position.Row, position.Tick, speed, ctx.Frame())
	for _, state := range t.OutputChannelStates() {
		fmt.Printf(",%d,%d", state.Period, state.Volume)
	}
	fmt.Println()
	t.ticks++
	return nil
}

func main() {
	rate := flag.Int("rate", 48000, "PCM sample rate")
	block := flag.Int("block", 1024, "frames per read")
	flag.Parse()
	if flag.NArg() != 1 || (*rate != 44100 && *rate != 48000) || *block <= 0 || *block > 48000 {
		log.Fatal("usage: capture-archive [-rate 44100|48000] [-block frames] module")
	}
	if err := capture(flag.Arg(0), *rate, *block); err != nil {
		log.Fatal(err)
	}
}

func capture(filename string, rate, block int) error {
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	m, err := mod.Parse(data)
	if err != nil {
		return err
	}
	replay, config, err := mod.NewReplay[int16](m, mod.WithPaula(), mod.WithDialect(mod.NoiseTracker))
	if err != nil {
		return err
	}
	traced := &trace{Replay: replay}
	format := audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	player, err := sequencer.NewReplayPlayer(format, traced, config)
	if err != nil {
		return err
	}
	pcm := audio.Buffer[int16]{make([]int16, block), make([]int16, block)}
	interleaved := make([]byte, 4*block)
	digest := sha256.New()
	fmt.Println("tick,order,row,subtick,speed,frame,period0,volume0,period1,volume1,period2,volume2,period3,volume3")
	frames := 0
	for frames < rate*900 {
		n, readErr := player.ReadFrames(pcm)
		for i := range n {
			binary.LittleEndian.PutUint16(interleaved[i*4:], uint16(pcm[0][i]))
			binary.LittleEndian.PutUint16(interleaved[i*4+2:], uint16(pcm[1][i]))
		}
		_, _ = digest.Write(interleaved[:4*n])
		frames += n
		if errors.Is(readErr, io.EOF) {
			fmt.Fprintf(os.Stderr, "EOF %d frames, %d ticks, PCM SHA-256 %x\n", frames, traced.ticks, digest.Sum(nil))
			return nil
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return fmt.Errorf("playback did not reach EOF within %d frames", rate*900)
}
