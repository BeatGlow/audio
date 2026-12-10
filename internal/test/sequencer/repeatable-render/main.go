// Command repeatable-render renders a module at two PCM rates.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"flag"
	"fmt"
	"hash"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
)

const (
	excerptStart  = 24 * time.Second
	excerptLength = 4 * time.Second
)

func main() {
	module := flag.String(
		"module",
		"internal/test/sequencer/baseline-effects/testdata/dmcjingl.it",
		"path to DrMcCoy's Jingle Bells IT module",
	)
	output := flag.String("out-dir", ".", "directory for the two reference WAV files")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *module, *output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, path, dir string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	module, err := it.Parse(raw)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, rate := range []int{44100, 48000} {
		a, traceA, err := render(ctx, module, rate, 113)
		if err != nil {
			return err
		}
		b, traceB, err := render(ctx, module, rate, 1024)
		if err != nil {
			return err
		}
		if traceA != traceB {
			return fmt.Errorf("%d Hz tick timelines differ between read sizes", rate)
		}
		if !bytes.Equal(a, b) {
			return fmt.Errorf("%d Hz WAV data differs between read sizes", rate)
		}
		file := filepath.Join(dir, fmt.Sprintf("jingle-bells-%d.wav", rate))
		if err := os.WriteFile(file, a, 0644); err != nil {
			return err
		}
		fmt.Printf("%d Hz, read sizes 113 and 1024: identical tick frames and WAV PCM\n", rate)
		fmt.Printf("  %s (PCM SHA-256 %x)\n", file, sha256.Sum256(a[44:]))
	}
	return nil
}

type tracedReplay struct {
	sequencer.Replay
	trace hash.Hash
}

func (r tracedReplay) StepTick(ctx *sequencer.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	pos := ctx.Position()
	fields := [4]uint64{uint64(pos.Order), uint64(pos.Row), uint64(pos.Tick), uint64(ctx.Frame())}
	var row [32]byte
	for i, field := range fields {
		binary.LittleEndian.PutUint64(row[8*i:], field)
	}
	_, err := r.trace.Write(row[:])
	return err
}

func render(ctx context.Context, module *it.Module, rate, block int) ([]byte, [sha256.Size]byte, error) {
	var wav bytes.Buffer
	trace := sha256.New()
	err := demoplay.RenderWAVAt(
		ctx,
		&wav,
		rate,
		block,
		func(format audio.Format) (audio.Source[float32], int, error) {
			replay, config, err := it.NewReplay[float32](module)
			if err != nil {
				return nil, 0, err
			}
			config.MixGain = .30
			player, err := sequencer.NewReplayPlayer(format, tracedReplay{
				Replay: replay,
				trace:  trace,
			}, config)
			if err != nil {
				return nil, 0, err
			}
			at, err := player.SeekTime(excerptStart)
			if err != nil {
				return nil, 0, err
			}
			if at != excerptStart {
				return nil, 0, fmt.Errorf("seek reached %s instead of %s", at, excerptStart)
			}
			return player, int(excerptLength * time.Duration(format.RateHz) / time.Second), nil
		},
	)
	return wav.Bytes(), [sha256.Size]byte(trace.Sum(nil)), err
}
