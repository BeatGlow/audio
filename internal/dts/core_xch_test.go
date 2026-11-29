package dts_test

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dts"
)

func TestDTSXChReconstructsLosslessCenterSurround(t *testing.T) {
	data := readFixture(t, "xll-xch-61.dts")
	_, firstSize, err := dts.ParseFrame(data)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := dts.NewDecoder(data[:firstSize])
	if err != nil {
		t.Fatal(err)
	}
	want := audio.Format{
		RateHz: 48000,
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		},
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
			audio.FrontCenter,
			audio.Subwoofer,
			audio.BackCenter,
			audio.SideLeft,
			audio.SideRight,
		},
	}
	if got := decoder.PCMFormat(); !got.Equal(want) {
		t.Fatalf("format = %+v, want %+v", got, want)
	}
	pcm := make([]byte, 0, 3072*7*4)
	samples := 0
	for len(data) > 0 {
		_, size, err := dts.ParseFrame(data)
		if err != nil {
			t.Fatal(err)
		}
		block, err := decoder.Decode(data[:size])
		if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != 7 {
			t.Fatalf(
				"PCM after %d samples: %d frames of %d channels, %v",
				samples,
				decodedFrames(block),
				len(planesAs[int32](block)),
				err,
			)
		}
		for n := range decodedFrames(block) {
			for _, speaker := range planesAs[int32](block) {
				pcm = binary.LittleEndian.AppendUint32(pcm, uint32(speaker[n])<<8)
			}
		}
		samples += decodedFrames(block)
		data = data[size:]
	}
	// FFmpeg's reference PCM in the layout above, with signed 24-bit samples
	// left-justified into 32-bit words. Include the decoder's first packet.
	const wantDigest = "7789b81f65d899a94116f5cf25562053c24240b7461aba209fcaeef7c80eb438"
	if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); samples != 3072 || got != wantDigest {
		t.Fatalf(
			"decoded %d samples with PCM SHA-256 %s, want 3072 samples and %s",
			samples,
			got,
			wantDigest,
		)
	}
}
