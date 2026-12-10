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

func TestMatroskaTrueHDDecodesLosslessPCMAndProducesStereoWaveform(t *testing.T) {
	const fixture = "../testdata/matroska-truehd-51.mka"
	data, err := os.ReadFile(fixture)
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
	const wantFrames = 2880
	const wantHash = "6d8a5e3035f0f1c68172a5a801d6e3aa5bf496c66e884c0fe4b5fddafbc6e1d2"
	packed := make([]byte, 0, wantFrames*len(want.Layout)*3)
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
				packed = append(packed, byte(sample), byte(sample>>8), byte(sample>>16))
			}
		}
	}
	if frames, hash := len(packed)/(len(want.Layout)*3), fmt.Sprintf("%x", sha256.Sum256(packed)); frames != wantFrames || hash != wantHash {
		t.Fatalf(
			"decoded %d frames and PCM SHA256 %s, want %d frames and %s",
			frames,
			hash,
			wantFrames,
			wantHash,
		)
	}
	file, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	wave, err := waveform.File(t.Context(), file, int64(len(data)), waveform.Options{})
	if err != nil || len(wave) != waveform.DefaultPoints {
		t.Fatalf("waveform returned %d points: %v", len(wave), err)
	}
	for i, want := range [][2]float32{{0.375, 0}, {0, 0.375}, {0.265, 0.265}, {}, {0.265, 0}, {0, 0.265}} {
		start, end := (i*waveform.DefaultPoints)/6+36, ((i+1)*waveform.DefaultPoints)/6-36
		got := dolbyPeaks(wave[start:end])
		for ch, target := range want {
			if got[ch] < target-0.025 || got[ch] > target+0.025 {
				t.Fatalf("tone %d, stereo channel %d = %.4f, want near %.4f", i, ch, got[ch], target)
			}
		}
	}
}
