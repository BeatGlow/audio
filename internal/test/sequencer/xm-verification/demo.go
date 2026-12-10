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
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func renderDemo(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	raw, err := fixtures.ReadFile("reference/testdata/korobeiniki.xm")
	if err != nil {
		return err
	}
	m, err := xm.Parse(raw)
	if err != nil {
		return err
	}
	phrase := func(format audio.Format) (audio.Source[float32], int, error) {
		r, c, err := xm.NewReplay[float32](m)
		if err != nil {
			return nil, 0, err
		}
		c.MixGain = .5
		player, err := sequencer.NewReplayPlayer(format, r, c)
		return player, 6 * format.RateHz, err
	}
	for _, rate := range []int{44100, 48000} {
		var first, second bytes.Buffer
		for _, pass := range []struct {
			size int
			dst  *bytes.Buffer
		}{{113, &first}, {1024, &second}} {
			if err := demoplay.RenderWAVAt(context.Background(), pass.dst, rate, pass.size, phrase); err != nil {
				return err
			}
		}
		if !bytes.Equal(first.Bytes(), second.Bytes()) {
			return fmt.Errorf("%d Hz: WAV data changed with read size", rate)
		}
		path := filepath.Join(dir, fmt.Sprintf("xm-korobeiniki-%d.wav", rate))
		if err := os.WriteFile(path, first.Bytes(), 0644); err != nil {
			return err
		}
		fmt.Printf("%d Hz, identical WAV PCM at read sizes 113 and 1024: %s\n", rate, path)
	}
	return nil
}
