package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

// renderDemo compares both read sizes before saving each two-rate WAV.
func renderDemo(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, demo := range []struct {
		fixture, name string
		deciSeconds   int
	}{
		{
			"baseline-check.mod",
			"mod-baseline",
			20,
		},
		{
			"ode-to-joy-effects.mod",
			"mod-ode-to-joy",
			65,
		},
	} {
		if err := renderDemoFixture(dir, demo.fixture, demo.name, demo.deciSeconds); err != nil {
			return err
		}
	}
	return nil
}

func renderDemoFixture(dir, fixture, name string, deciSeconds int) error {
	raw, err := documents.ReadFile("reference/testdata/" + fixture)
	if err != nil {
		return err
	}
	m, err := mod.Parse(raw)
	if err != nil {
		return err
	}
	phrase := func(format audio.Format) (audio.Source[float32], int, error) {
		r, c, err := mod.NewReplay[float32](m, mod.WithSoftware(), mod.WithDialect(mod.ProTracker))
		if err != nil {
			return nil, 0, err
		}
		c.MixGain = .5
		player, err := sequencer.NewReplayPlayer(format, r, c)
		return player, deciSeconds * format.RateHz / 10, err
	}
	for _, rate := range []int{44100, 48000} {
		var first, second bytes.Buffer
		for _, pass := range []struct {
			size int
			dst  *bytes.Buffer
		}{{
			113,
			&first,
		}, {
			1024,
			&second,
		}} {
			if err := demoplay.RenderWAVAt(context.Background(), pass.dst, rate, pass.size, phrase); err != nil {
				return err
			}
		}
		if !bytes.Equal(first.Bytes(), second.Bytes()) {
			return fmt.Errorf("%d Hz: WAV data changed with read size", rate)
		}
		path := filepath.Join(dir, fmt.Sprintf("%s-%d.wav", name, rate))
		if err := os.WriteFile(path, first.Bytes(), 0644); err != nil {
			return err
		}
		fmt.Printf("%d Hz, identical WAV PCM at read sizes 113 and 1024: %s\n", rate, path)
	}
	return nil
}
