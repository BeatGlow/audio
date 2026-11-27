package dts_test

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/pcmformat"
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
	want := pcmformat.Format{
		RateHz: 48000, Encoding: pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: 24},
		Layout: pcmformat.ChannelLayout{pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter,
			pcmformat.LFE, pcmformat.BackCenter, pcmformat.SideLeft, pcmformat.SideRight},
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
		if err != nil || block.Frames() != 512 || len(block.Int32) != 7 {
			t.Fatalf("PCM after %d samples: %d frames of %d channels, %v", samples, block.Frames(), len(block.Int32), err)
		}
		for n := range block.Frames() {
			for _, speaker := range block.Int32 {
				pcm = binary.LittleEndian.AppendUint32(pcm, uint32(speaker[n])<<8)
			}
		}
		samples += block.Frames()
		data = data[size:]
	}
	// FFmpeg's reference PCM in the layout above, with signed 24-bit samples
	// left-justified into 32-bit words. Include the decoder's first packet.
	const wantDigest = "7789b81f65d899a94116f5cf25562053c24240b7461aba209fcaeef7c80eb438"
	if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); samples != 3072 || got != wantDigest {
		t.Fatalf("decoded %d samples with PCM SHA-256 %s, want 3072 samples and %s", samples, got, wantDigest)
	}
}
