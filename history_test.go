package audio_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestHistoryKeepsSpectrumWindowsAndExcludesGapsFromConsecutivePCM(t *testing.T) {
	history := newStereoHistory(t, 8)
	addStereo(t, history, 4, 37, 1, 2, 3)
	continuous := stereoBuffer(3)
	beforeGap, ok := history.SnapshotConsecutive(continuous)
	if !ok {
		t.Fatal("initial PCM did not make a complete consecutive window")
	}

	addStereo(t, history, 4, 42, 6, 7)
	filled := stereoBuffer(7)
	if !history.Snapshot(filled) || !stereoEqual(filled, 1, 2, 3, 0, 0, 6, 7) {
		t.Fatalf("gap-filled snapshot = %v", filled)
	}
	afterGap, ok := history.SnapshotConsecutive(continuous)
	if ok || beforeGap == afterGap {
		t.Fatal("short gap did not break the consecutive window and its generation")
	}

	addStereo(t, history, 4, 42, 99, 99, 8, 9)
	addStereo(t, history, 3, 46, 99, 99)
	window := stereoBuffer(8)
	if !history.Snapshot(window) || !stereoEqual(window, 2, 3, 0, 0, 6, 7, 8, 9) {
		t.Fatalf("snapshot after overlapping and stale batches = %v", window)
	}
	generation, ok := history.SnapshotConsecutive(continuous)
	if !ok || generation != afterGap || !stereoEqual(continuous, 7, 8, 9) {
		t.Fatalf("consecutive snapshot after new PCM = %v, generation %d", continuous, generation)
	}

	addStereo(t, history, 4, 100, 11)
	if history.Snapshot(filled) {
		t.Fatal("history retained an old window across a gap larger than its capacity")
	}
	history.AdvanceEpoch(5)
	addStereo(t, history, 4, 101, 12, 13)
	if history.CaptureEpoch() != 5 || history.Snapshot(audio.Buffer[float32]{window[0][:1], window[1][:1]}) {
		t.Fatal("a stale batch restored samples from an invalidated capture epoch")
	}
}

func TestHistoryUsesFrameOffsetsForHopAlignedAndGrowingWindows(t *testing.T) {
	history := newStereoHistory(t, 10)
	window := stereoBuffer(4)
	addStereo(t, history, 2, 5, 5, 6)
	ok, end, generation, gridStart, n := history.SnapshotGrowingAt(window, 0, 3)
	if !ok || end != 7 || n != 2 || gridStart != 7 || !stereoEqual(audio.Buffer[float32]{window[0][:n], window[1][:n]}, 5, 6) {
		t.Fatalf("growing window = %v, %d, %d, %d, %v", ok, end, gridStart, n, window)
	}

	addStereo(t, history, 2, 7, 7, 8, 9, 10, 11, 12, 13)
	ok, end, activeGeneration, gridStart := history.SnapshotAt(window, 0, 3)
	if !ok || end != 12 || gridStart != 9 || activeGeneration != generation ||
		!stereoEqual(window, 8, 9, 10, 11) {
		t.Fatalf("aligned window = %v, boundary %d from %d, %v", ok, end, gridStart, window)
	}
	if ok, _, _, _ := history.SnapshotAt(window, 15, 3); ok {
		t.Fatal("window became ready before the next hop")
	}
	addStereo(t, history, 3, 500, 21, 22, 23, 24)
	ok, end, activeGeneration, gridStart = history.SnapshotAt(window, 0, 3)
	if !ok || end != 504 || gridStart != 504 || activeGeneration == generation ||
		!stereoEqual(window, 21, 22, 23, 24) {
		t.Fatalf("restarted window = %v, boundary %d from %d, %v", ok, end, gridStart, window)
	}
}

func newStereoHistory(t *testing.T, capacity int) *audio.History[float32] {
	t.Helper()
	h, err := audio.NewHistory[float32](audio.Format{
		RateHz: 48000,
		Layout: audio.StereoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, capacity)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func addStereo(t *testing.T, h *audio.History[float32], epoch, first uint64, values ...float32) {
	t.Helper()
	right := make([]float32, len(values))
	for i, value := range values {
		right[i] = -value
	}
	if err := h.AddBlock(audio.Buffer[float32]{values, right}, epoch, first); err != nil {
		t.Fatal(err)
	}
}

func stereoBuffer(frames int) audio.Buffer[float32] {
	return audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
}

func stereoEqual(buffer audio.Buffer[float32], left ...float32) bool {
	if len(buffer[1]) != len(left) || !slices.Equal(buffer[0], left) {
		return false
	}
	for i, value := range left {
		if buffer[1][i] != -value {
			return false
		}
	}
	return true
}

func TestHistoryWrapsMultichannelPlanesAndFillsGapsWithPCMSilence(t *testing.T) {
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.StereoSubwooferLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	h, err := audio.NewHistory[uint8](format, 4)
	if err != nil {
		t.Fatal(err)
	}
	first := audio.Buffer[uint8]{{1, 2}, {3, 4}, {5, 6}}
	if err := h.AddBlock(first, 2, 10); err != nil {
		t.Fatal(err)
	}
	first[0][1] = 99 // History owns a copy of the submitted samples.
	if err := h.AddBlock(audio.Buffer[uint8]{{7, 8}, {9, 10}, {11, 12}}, 2, 13); err != nil {
		t.Fatal(err)
	}
	if err := h.AddBlock(audio.Buffer[uint8]{{1}, {2, 3}, {4}}, 3, 0); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("ragged block returned %v", err)
	}
	got := audio.Buffer[uint8]{make([]uint8, 4), make([]uint8, 4), make([]uint8, 4)}
	if !h.Snapshot(got) || h.CaptureEpoch() != 2 {
		t.Fatal("the rejected block changed the active capture")
	}
	want := audio.Buffer[uint8]{{2, 128, 7, 8}, {4, 128, 9, 10}, {6, 128, 11, 12}}
	for ch := range want {
		if !slices.Equal(got[ch], want[ch]) {
			t.Fatalf("channel %d = %v, want %v", ch, got[ch], want[ch])
		}
	}
}
