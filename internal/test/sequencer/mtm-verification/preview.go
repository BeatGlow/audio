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
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mtm"
)

func renderPreviews(m *mtm.Module, item entry, dir string, rate int) error {
	switch {
	case item.Rank == 1:
		return rankedPreview(m, previewPath(dir, "one-must-fall-1", rate), rate)
	case item.Filename == "frere-jacques.mtm":
		return preview(
			m,
			mtm.RenaissanceGUS,
			previewPath(dir, "frere-jacques", rate),
			"frere-jacques",
			rate,
			0,
			13*time.Second,
		)
	case item.Filename == "reuse-offset-loops.mtm":
		return preview(
			m,
			mtm.RenaissanceGUS,
			previewPath(dir, "track-reuse-and-offsets", rate),
			"track-reuse-and-offsets",
			rate,
			0,
			1650*time.Millisecond,
		)
	case item.Filename == "short-patterns.mtm":
		return preview(
			m,
			mtm.OpenMPT,
			previewPath(dir, "short-patterns", rate),
			"short-patterns",
			rate,
			0,
			1800*time.Millisecond,
		)
	case item.Filename == "timing.mtm":
		if err := preview(
			m,
			mtm.RenaissanceGUS,
			previewPath(dir, "renaissance-timing", rate),
			"renaissance-timing",
			rate,
			0,
			4*time.Second,
		); err != nil {
			return err
		}
		return preview(
			m,
			mtm.OpenMPT,
			previewPath(dir, "openmpt-timing", rate),
			"openmpt-timing",
			rate,
			0,
			4*time.Second,
		)
	}
	return nil
}

func previewPath(dir, name string, rate int) string {
	return filepath.Join(dir, fmt.Sprintf("%s-%d.wav", name, rate))
}

func rankedPreview(m *mtm.Module, path string, rate int) error {
	return preview(m, mtm.RenaissanceGUS, path, "one-must-fall-1", rate, 16*time.Second, 24*time.Second)
}

func preview(m *mtm.Module, profile mtm.Profile, path, name string, rate int, start, duration time.Duration) error {
	phrase := func(format audio.Format) (audio.Source[float32], int, error) {
		replay, config, err := mtm.NewReplay[float32](m, mtm.WithProfile(profile))
		if err != nil {
			return nil, 0, err
		}
		if profile == mtm.RenaissanceGUS {
			config.MixGain = 0.85
		}
		player, err := sequencer.NewReplayPlayer(format, replay, config)
		if err != nil {
			return nil, 0, err
		}
		if _, err := player.SeekTime(start); err != nil {
			return nil, 0, err
		}
		frames := int(duration * time.Duration(rate) / time.Second)
		return &previewFade{
			Source: player,
			end:    frames,
			edge:   max(1, rate/100),
		}, frames, nil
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
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, first.Bytes(), 0o644)
}

func checkPreview(wav []byte, name string, rate, frames int) error {
	left, right, err := demoqa.Stereo16(wav, rate, frames)
	if err != nil {
		return err
	}
	timing := name == "renaissance-timing" || name == "openmpt-timing"
	for index, channel := range [][]float64{left, right} {
		var peak, energy float64
		for _, value := range channel {
			peak = max(peak, math.Abs(value))
			energy += value * value
		}
		if peak >= 32767.0/32768 || (index == 0 || !timing) && energy/float64(frames) < 0.0001 {
			return fmt.Errorf("%s preview channel is silent or clipped", name)
		}
	}
	band := func(start, seconds, hz float64) float64 {
		begin := int(start * float64(rate))
		end := begin + int(seconds*float64(rate))
		return demoqa.BandLevel(left[begin:end], hz, rate)
	}
	switch name {
	case "frere-jacques":
		for _, note := range []struct{ start, hz float64 }{
			{
				0.055,
				261.63,
			}, {
				0.41,
				293.67,
			}, {
				0.75,
				329.63,
			},
		} {
			if level := band(note.start, 0.17, note.hz); level < 0.03 {
				return fmt.Errorf("expected melody note %.2f Hz near %.3f sec, got level %.4f", note.hz, note.start, level)
			}
		}
	case "renaissance-timing", "openmpt-timing":
		low, high := 130.81, 261.63
		if name == "renaissance-timing" {
			low, high = high, low
		}
		// The paired Fxx commands put the octave changes at different
		// times even though both profiles read the same note cells.
		if first, second := band(3.01, 0.06, low), band(3.43, 0.06, high); first < 0.07 || second < 0.07 ||
			first < 3*band(3.01, 0.06, high) || second < 3*band(3.43, 0.06, low) {
			return fmt.Errorf("%s preview did not play the expected octave changes", name)
		}
	case "short-patterns":
		// At the default tempo the second eight-row pattern begins at 0.96 s.
		if low, high := band(0.20, 0.12, 130.81), band(1.05, 0.12, 261.63); low < 0.07 || high < 0.07 ||
			low < 3*band(0.20, 0.12, 261.63) || high < 3*band(1.05, 0.12, 130.81) {
			return errors.New("short pattern preview did not advance to the second octave")
		}
	case "track-reuse-and-offsets":
		// Both hard-panned channels read the same sustained offset sample.
		for i := rate * 14 / 100; i < rate*21/100; i++ {
			if math.Abs(left[i]-right[i]) > 0.001 {
				return errors.New("reused track produced different offset samples on left and right")
			}
		}
		if level := band(0.14, 0.07, 130.81); level < 0.10 {
			return fmt.Errorf("reused track lost its offset tone, got level %.4f", level)
		}
		for i := rate * 155 / 100; i < rate*161/100; i++ {
			if math.Abs(left[i])+math.Abs(right[i]) > 0.001 {
				return errors.New("reused track kept playing after the note cut")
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
