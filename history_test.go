package audio_test

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp"
)

func TestHistoryKeepsSpectrumWindowsAndExcludesGapsFromConsecutivePCM(t *testing.T) {
	history := audio.NewHistory(8)
	history.AddBatch(batch(4, 37, 1, 2, 3))
	continuous := make([]dsp.Stereo, 3)
	beforeGap, ok := history.SnapshotConsecutive(continuous)
	if !ok {
		t.Fatal("initial PCM did not make a complete consecutive window")
	}

	history.AddBatch(batch(4, 42, 6, 7))
	filled := make([]dsp.Stereo, 7)
	if !history.Snapshot(filled) || !slices.Equal(filled, stereo(1, 2, 3, 0, 0, 6, 7)) {
		t.Fatalf("gap-filled snapshot = %v", filled)
	}
	afterGap, ok := history.SnapshotConsecutive(continuous)
	if ok || beforeGap == afterGap {
		t.Fatal("short gap did not break the consecutive window and its generation")
	}

	history.AddBatch(batch(4, 42, 99, 99, 8, 9))
	history.AddBatch(batch(3, 46, 99, 99))
	window := make([]dsp.Stereo, 8)
	if !history.Snapshot(window) || !slices.Equal(window, stereo(2, 3, 0, 0, 6, 7, 8, 9)) {
		t.Fatalf("snapshot after overlapping and stale batches = %v", window)
	}
	generation, ok := history.SnapshotConsecutive(continuous)
	if !ok || generation != afterGap || !slices.Equal(continuous, stereo(7, 8, 9)) {
		t.Fatalf("consecutive snapshot after new PCM = %v, generation %d", continuous, generation)
	}

	history.AddBatch(batch(4, 100, 11))
	if history.Snapshot(filled) {
		t.Fatal("history retained an old window across a gap larger than its capacity")
	}
	history.AdvanceEpoch(5)
	history.AddBatch(batch(4, 101, 12, 13))
	if history.CaptureEpoch() != 5 || history.Snapshot(window[:1]) {
		t.Fatal("a stale batch restored samples from an invalidated capture epoch")
	}
}

func TestHistoryUsesFrameOffsetsForHopAlignedAndGrowingWindows(t *testing.T) {
	history := audio.NewHistory(10)
	window := make([]dsp.Stereo, 4)
	history.AddBatch(batch(2, 5, 5, 6))
	ok, end, generation, gridStart, n := history.SnapshotGrowingAt(window, 0, 3)
	if !ok || end != 7 || n != 2 || gridStart != 7 || !slices.Equal(window[:n], stereo(5, 6)) {
		t.Fatalf("growing window = %v, %d, %d, %d, %v", ok, end, gridStart, n, window[:n])
	}

	history.AddBatch(batch(2, 7, 7, 8, 9, 10, 11, 12, 13))
	ok, end, activeGeneration, gridStart := history.SnapshotAt(window, 0, 3)
	if !ok || end != 12 || gridStart != 9 || activeGeneration != generation ||
		!slices.Equal(window, stereo(8, 9, 10, 11)) {
		t.Fatalf("aligned window = %v, boundary %d from %d, %v", ok, end, gridStart, window)
	}
	if ok, _, _, _ := history.SnapshotAt(window, 15, 3); ok {
		t.Fatal("window became ready before the next hop")
	}
	history.AddBatch(batch(3, 500, 21, 22, 23, 24))
	ok, end, activeGeneration, gridStart = history.SnapshotAt(window, 0, 3)
	if !ok || end != 504 || gridStart != 504 || activeGeneration == generation ||
		!slices.Equal(window, stereo(21, 22, 23, 24)) {
		t.Fatalf("restarted window = %v, boundary %d from %d, %v", ok, end, gridStart, window)
	}
}

func batch(epoch, first uint64, values ...float32) audio.StreamBatch {
	b := audio.StreamBatch{Epoch: epoch, FirstFrame: first, Frames: make([]audio.StereoSample, len(values))}
	for i, value := range values {
		b.Frames[i] = audio.StereoSample{Left: value, Right: -value}
	}
	return b
}

func stereo(values ...float32) []dsp.Stereo {
	out := make([]dsp.Stereo, len(values))
	for i, value := range values {
		out[i] = dsp.Stereo{value, -value}
	}
	return out
}
