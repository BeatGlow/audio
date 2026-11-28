package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/mtm"
)

func preview(m *mtm.Module, dir, name string, rate int, start, duration time.Duration) error {
	phrase := func(format audio.PCMFormat) (audio.Source[float32], int, error) {
		replay, config, err := mtm.NewReplay[float32](m, mtm.RenaissanceGUS)
		if err != nil {
			return nil, 0, err
		}
		config.MixGain = 0.85
		player, err := tracker.NewReplayPlayer(format, replay, config)
		if err != nil {
			return nil, 0, err
		}
		if _, err := player.SeekTime(start); err != nil {
			return nil, 0, err
		}
		frames := int(duration * time.Duration(rate) / time.Second)
		return &previewFade{Source: player, end: frames, edge: max(1, rate/100)}, frames, nil
	}
	var first, second bytes.Buffer
	if err := demoplay.RenderWAVAt(context.Background(), &first, rate, 113, phrase); err != nil {
		return err
	}
	if err := demoplay.RenderWAVAt(context.Background(), &second, rate, 1024, phrase); err != nil {
		return err
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		return errors.New("WAV changed with read size")
	}
	frames := int(duration * time.Duration(rate) / time.Second)
	if err := checkPreview(first.Bytes(), name, rate, frames); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%d.wav", name, rate)), first.Bytes(), 0o644)
}

func checkPreview(wav []byte, name string, rate, frames int) error {
	left, right, err := demoqa.Stereo16(wav, rate, frames)
	if err != nil {
		return err
	}
	for _, channel := range [][]float64{left, right} {
		var peak, energy float64
		for _, value := range channel {
			peak = max(peak, math.Abs(value))
			energy += value * value
		}
		if peak >= 32767.0/32768 || energy/float64(frames) < 0.0001 {
			return fmt.Errorf("%s preview channel is silent or clipped", name)
		}
	}
	if name == "frere-jacques" {
		for _, note := range []struct{ start, hz float64 }{
			{0.055, 261.63}, {0.41, 293.67}, {0.75, 329.63},
		} {
			start := int(note.start * float64(rate))
			end := start + int(0.17*float64(rate))
			if level := demoqa.BandLevel(left[start:end], note.hz, rate); level < 0.03 {
				return fmt.Errorf("expected melody note %.2f Hz near %.3f sec, got level %.4f", note.hz, note.start, level)
			}
		}
	}
	return nil
}

type previewFade struct {
	audio.Source[float32]
	frame, end, edge int
}

func (p *previewFade) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	n, err := p.Source.ReadFrames(dst)
	for i := range n {
		position := p.frame + i
		gain := float32(max(0, min(position, p.end-1-position, p.edge))) / float32(p.edge)
		for _, plane := range dst {
			plane[i] *= gain
		}
	}
	p.frame += n
	return n, err
}
