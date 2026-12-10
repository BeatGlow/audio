package waveform_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestMatroskaCorelessDTSHDProducesNativePCMAndWaveform(t *testing.T) {
	data, err := os.ReadFile("../testdata/matroska-dts-xll-51.mka")
	if err != nil {
		t.Fatal(err)
	}
	d, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	want := decodedFormat(48000, audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
		audio.FrontCenter,
		audio.Subwoofer,
		audio.SideLeft,
		audio.SideRight,
	}, audio.SignedPCM, 24)
	if got := d.PCMFormat(); !got.Equal(want) {
		t.Fatalf("format = %+v, want %+v", got, want)
	}

	const pcmBytes = 3072 * 6 * 3
	pcm := make([]byte, 0, pcmBytes)
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			break
		}
		if err != nil || block.Frames() == 0 || len(block) != len(want.Layout) {
			t.Fatalf("decoded %d frames in %d planes: %v", block.Frames(), len(block), err)
		}
		for i := range block.Frames() {
			for _, plane := range block {
				sample := plane[i]
				pcm = append(pcm, byte(sample), byte(sample>>8), byte(sample>>16))
			}
		}
	}
	const hash = "b810c5fc80fc13ddffb660c5446382281ae3082ba1ec6d42da22999f0f9fa89e"
	if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); len(pcm) != pcmBytes || got != hash {
		t.Fatalf(
			"decoded %d PCM bytes (SHA256 %s), want %d bytes (SHA256 %s)",
			len(pcm),
			got,
			pcmBytes,
			hash,
		)
	}
	wave, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil || len(wave) != waveform.DefaultPoints {
		t.Fatalf("waveform returned %d points: %v", len(wave), err)
	}
	if silent := dolbyPeaks(wave[:600]); silent != [2]float32{} {
		t.Fatalf("the silent lead-in produced stereo peaks %v", silent)
	}
	if peak := dolbyPeaks(wave[700:]); peak != [2]float32{1, 1} {
		t.Fatalf("the reference signal produced stereo peaks %v, want [1 1]", peak)
	}
}

func TestMatroskaDTSCoreSurroundProducesCompleteWaveform(t *testing.T) {
	for _, tc := range []struct {
		name, file string
	}{
		{
			"scalar subbands",
			"matroska-dts-core-51.mka",
		},
		{
			"vector quantization and prediction",
			"matroska-dts-core-vq-adpcm-51.mka",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile("../testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			points, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil || len(points) != waveform.DefaultPoints {
				t.Fatalf("waveform returned %d points: %v", len(points), err)
			}
			for section, region := range [][][2]float32{points[:len(points)/2], points[len(points)/2:]} {
				peaks := dolbyPeaks(region)
				if peaks[0] < 0.1 || peaks[1] < 0.1 || peaks[0] > 1 || peaks[1] > 1 {
					t.Fatalf("waveform half %d has unexpected stereo peaks %v", section, peaks)
				}
			}
		})
	}
}

func TestMatroskaDTSHDCombinesCoreAndResidualForWaveform(t *testing.T) {
	data, err := os.ReadFile("../testdata/matroska-dts-xll-residual-71.mka")
	if err != nil {
		t.Fatal(err)
	}
	points, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil || len(points) != waveform.DefaultPoints {
		t.Fatalf("waveform returned %d points: %v", len(points), err)
	}
	if peak := dolbyPeaks(points[len(points)/2:]); peak[0] < 0.5 || peak[1] < 0.5 {
		t.Fatalf("the decoded reference bed produced weak stereo peaks %v", peak)
	}
}
