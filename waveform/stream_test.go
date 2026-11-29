package waveform_test

import (
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/waveform"
)

func TestStreamWaveFormDropsOldPeaksAndClearsWhenCaptureRestarts(t *testing.T) {
	var wave waveform.StreamWaveForm
	pcm := audio.Buffer[float32]{
		make([]float32, waveform.DefaultLiveFramesPerPoint),
		make([]float32, waveform.DefaultLiveFramesPerPoint),
	}
	for i := range waveform.DefaultLiveWindowPoints + 2 {
		pcm[1][0] = -0.25
		if i == 1 || i == waveform.DefaultLiveWindowPoints+1 {
			pcm[1][0] = -0.75
		}
		wave.AddBatch(waveform.StreamBatch{
			PCM:        pcm,
			Epoch:      1,
			FirstFrame: uint64(i * pcm.Frames()),
		})
	}
	var points [waveform.DefaultLiveWindowPoints + 1][2]float32
	n := wave.ReadLatest(points[:])
	quiet := [2]float32{0, 0.25}
	if n != waveform.DefaultLiveWindowPoints || points[0] != quiet || points[n-2] != quiet ||
		points[n-1] != [2]float32{0, 0.75} {
		t.Fatalf("recent waveform has the wrong channel peaks or length %d", n)
	}
	pcm[1][0] = -0.5
	wave.AddBatch(waveform.StreamBatch{
		PCM:   pcm,
		Epoch: 2,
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
	wave.AddBatch(waveform.StreamBatch{
		PCM: audio.Buffer[float32]{
			{0.5, 0.25},
			{0, 0},
		},
	})
	if n := wave.ReadLatest(points[:]); n != 0 {
		t.Fatalf("received %d complete points before the first 3-frame bin ended", n)
	}
	wave.AddBatch(waveform.StreamBatch{
		FirstFrame: 3, // The missing third frame completes the first bin.
		PCM: audio.Buffer[float32]{
			{0, 0, 0.625, 0.125},
			{0.75, 0.25, 0, 0},
		},
	})
	if n := wave.ReadLatest(points[:]); n != 2 || points[0] != [2]float32{0.5, 0} || points[1] != [2]float32{0, 0.75} {
		t.Fatalf("got %d peaks %v after the gap, want the first two bins", n, points)
	}
	wave.AddBatch(waveform.StreamBatch{
		FirstFrame: 7,
		PCM: audio.Buffer[float32]{
			{0.25},
			{0},
		},
	})
	if n := wave.ReadLatest(points[:]); n != 2 || points[0] != [2]float32{0, 0.75} || points[1] != [2]float32{0.625, 0} {
		t.Fatalf("got %d peaks %v, want the last two bins", n, points)
	}
}

func TestStreamWaveFormKeepsCompleteStereoBatches(t *testing.T) {
	wave, err := waveform.NewStreamWaveForm(waveform.Options{
		SampleRate:          4,
		LivePointsPerSecond: 4,
		LiveWindowPoints:    4,
	})
	if err != nil {
		t.Fatal(err)
	}
	pcm := audio.Buffer[float32]{
		{0.25, 0.5},
		{-0.125, -0.25},
	}
	wave.AddBatch(waveform.StreamBatch{
		PCM:   pcm,
		Epoch: 1,
	})
	pcm[0][0] = 1
	wave.AddBatch(waveform.StreamBatch{
		PCM: audio.Buffer[float32]{
			{1},
			{1, 1},
		},
		Epoch: 2,
	})
	wave.AddBatch(waveform.StreamBatch{
		PCM: audio.Buffer[float32]{
			{0.75, 0.625},
			{-0.875, -0.5},
		},
		Epoch:      1,
		FirstFrame: 1,
	})
	var peaks [3][2]float32
	want := [3][2]float32{
		{0.25, 0.125},
		{0.5, 0.25},
		{0.625, 0.5},
	}
	if n := wave.ReadLatest(peaks[:]); n != len(want) || peaks != want {
		t.Fatalf("got %d peaks %v, want %v", n, peaks, want)
	}
}
