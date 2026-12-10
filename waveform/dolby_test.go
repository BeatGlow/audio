package waveform_test

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestMatroskaDolbyKeepsSpeakerOrderAndFeedsTheWaveform(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		layout  audio.Layout
		frames  int
		lfeTone bool
	}{
		{
			"matroska-ac3.mka",
			audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			18176,
			false,
		},
		{
			"matroska-eac3.mka",
			audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.SideLeft,
				audio.SideRight,
			},
			22784,
			true,
		},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			data, err := os.ReadFile("../testdata/" + tc.fixture)
			if err != nil {
				t.Fatal(err)
			}
			d, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			want := decodedFormat(48000, tc.layout, audio.FloatPCM, 32)
			if got := d.PCMFormat(); !got.Equal(want) {
				t.Fatalf("format = %+v, want %+v", got, want)
			}
			var frames int
			for {
				block, err := d.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil || block.Frames() == 0 || len(block) != len(tc.layout) {
					t.Fatalf("decoded block has %d frames, %d planes: %v", block.Frames(), len(block), err)
				}
				frames += block.Frames()
			}
			if frames != tc.frames {
				t.Fatalf("decoded %d frames, want %d", frames, tc.frames)
			}
			peaks, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil || len(peaks) != waveform.DefaultPoints {
				t.Fatalf("waveform returned %d points: %v", len(peaks), err)
			}
			left := dolbyPeaks(peaks[256:460])
			right := dolbyPeaks(peaks[1380:1490])
			if left[0] < 0.40 || left[1] > 0.04 || right[1] < 0.40 || right[0] > 0.04 {
				t.Fatalf("isolated left and right waveform peaks are %v and %v", left, right)
			}
			if tc.lfeTone {
				if lfe := dolbyPeaks(peaks[650:900]); lfe[0] > 0.04 || lfe[1] > 0.04 {
					t.Fatalf("disconnected LFE leaked into stereo peaks %v", lfe)
				}
			}
		})
	}
}

func TestMatroskaEAC3DependentSubstreamProducesCompleteWaveform(t *testing.T) {
	data, err := os.ReadFile("../testdata/matroska-eac3-71.mka")
	if err != nil {
		t.Fatal(err)
	}
	points, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil || len(points) != waveform.DefaultPoints {
		t.Fatalf("waveform returned %d points: %v", len(points), err)
	}
	for section, region := range [][][2]float32{points[:len(points)/2], points[len(points)/2:]} {
		peaks := dolbyPeaks(region)
		if peaks[0] < 0.15 || peaks[1] < 0.15 || peaks[0] > 1 || peaks[1] > 1 {
			t.Fatalf("waveform half %d has unexpected stereo peaks %v", section, peaks)
		}
	}
}

func dolbyPeaks(wave [][2]float32) [2]float32 {
	var peak [2]float32
	for _, point := range wave {
		peak[0] = max(peak[0], point[0])
		peak[1] = max(peak[1], point[1])
	}
	return peak
}

func BenchmarkMatroskaDolbyWaveform(b *testing.B) {
	for _, fixture := range []string{"matroska-ac3.mka", "matroska-eac3.mka"} {
		b.Run(fixture, func(b *testing.B) {
			data, err := os.ReadFile("../testdata/" + fixture)
			if err != nil {
				b.Fatal(err)
			}
			var source bytes.Reader
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				source.Reset(data)
				if _, err := waveform.File(b.Context(), &source, int64(len(data)), waveform.Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
