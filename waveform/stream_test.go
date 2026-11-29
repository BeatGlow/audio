package waveform_test

import (
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/waveform"
)

func TestStreamWaveFormDropsOldPeaksAndClearsWhenCaptureRestarts(t *testing.T) {
	var wave waveform.StreamWaveForm
	frames := make([]audio.StereoSample, waveform.DefaultLiveFramesPerPoint)
	for i := range waveform.DefaultLiveWindowPoints + 2 {
		frames[0].Right = -0.25
		if i == 1 || i == waveform.DefaultLiveWindowPoints+1 {
			frames[0].Right = -0.75
		}
		wave.AddBatch(audio.StreamBatch{
			Frames:     frames,
			Epoch:      1,
			FirstFrame: uint64(i * len(frames)),
		})
	}
	var points [waveform.DefaultLiveWindowPoints + 1][2]float32
	n := wave.ReadLatest(points[:])
	quiet := [2]float32{0, 0.25}
	if n != waveform.DefaultLiveWindowPoints || points[0] != quiet || points[n-2] != quiet ||
		points[n-1] != [2]float32{0, 0.75} {
		t.Fatalf("recent waveform has the wrong channel peaks or length %d", n)
	}
	frames[0].Right = -0.5
	wave.AddBatch(audio.StreamBatch{
		Frames: frames,
		Epoch:  2,
	})
	if n := wave.ReadLatest(points[:]); n != 1 || points[0] != [2]float32{0, 0.5} {
		t.Fatalf("first peak after restart = %v in %d points, want a single right-hand peak", points[0], n)
	}
}

func TestStreamWaveFormOptionsKeepFractionalTimingAcrossDrops(t *testing.T) {
	wave, err := waveform.NewStreamWaveForm(waveform.Options{
		SampleRate:          5,
		LivePointsPerSecond: 2,
		LiveWindowPoints:    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	var points [3][2]float32
	wave.AddBatch(audio.StreamBatch{Frames: []audio.StereoSample{
		{Left: 0.5},
		{Left: 0.25},
	}})
	if n := wave.ReadLatest(points[:]); n != 0 {
		t.Fatalf("received %d complete points before the first 3-frame bin ended", n)
	}
	wave.AddBatch(audio.StreamBatch{
		FirstFrame: 3, // The missing third frame completes the first bin.
		Frames: []audio.StereoSample{
			{Right: 0.75},
			{Right: 0.25},
			{Left: 0.625},
			{Left: 0.125},
		},
	})
	if n := wave.ReadLatest(points[:]); n != 2 || points[0] != [2]float32{0.5, 0} || points[1] != [2]float32{0, 0.75} {
		t.Fatalf("got %d peaks %v after the gap, want the first two bins", n, points)
	}
	wave.AddBatch(audio.StreamBatch{
		FirstFrame: 7,
		Frames:     []audio.StereoSample{{Left: 0.25}},
	})
	if n := wave.ReadLatest(points[:]); n != 2 || points[0] != [2]float32{0, 0.75} || points[1] != [2]float32{0.625, 0} {
		t.Fatalf("got %d peaks %v, want the last two bins", n, points)
	}
}
