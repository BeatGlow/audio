package heaac_test

import (
	"encoding/hex"
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
)

func TestHEAACDetectsCorruptExtensionCRC(t *testing.T) {
	asc := &mpeg4audio.ASC{
		ObjectType:                 2,
		SamplingFrequency:          24000,
		ChannelConfiguration:       1,
		ExtensionSamplingFrequency: 48000,
		SBR:                        1,
	}
	d, err := heaac.NewDecoder(asc)
	if err != nil {
		t.Fatal(err)
	}
	// A silent SCE and an EXT_SBR_DATA_CRC fill with a zero header flag.
	// The covered bits are the flag and one padding bit, both zero.
	valid := [...]byte{0x00, 0x00, 0x00, 0x06, 0x2e, 0x00, 0x0e}
	pcm, err := d.Decode(valid[:])
	if err != nil || len(pcm) != 1 || pcm.Frames() != 2048 {
		t.Fatalf("protected access unit produced %d frames in %d planes: %v",
			pcm.Frames(), len(pcm), err)
	}
	corrupt := valid
	corrupt[6] ^= 0x40
	if pcm, err := d.Decode(corrupt[:]); err == nil || pcm.Frames() != 0 {
		t.Fatalf("bad SBR CRC produced %d frames: %v", pcm.Frames(), err)
	}
}

func FuzzDecodeAACAccessUnitReturnsFinitePCMOrError(f *testing.F) {
	// ASC and an access unit from the synthetic 44.1 kHz stereo PS fixture.
	rawConfig, err := hex.DecodeString("138856e5a54880")
	if err != nil {
		f.Fatal(err)
	}
	packet, err := hex.DecodeString("0126f61956161584834810842c2610139e77999994c3bf83aea2b27a00cccccccccccccccccdd5ee4b2eeeeeef26c57d9637c6774a929896a59314c94d2dc7e42471fde3f41b9ff7fccf01f98fee7f53f99fb4f80e3108f78b5ec160ffb5c00000000000000000000068a85b12da3eea8800de65bed82797924821837bb35019ff7ff3f7fb4d7fff6fffe5ffe3ffe94cfbfffd1fff8fff5fffd7f405be35500f81c2f531fffafef8ff605fff9fdfe23fb4000001c0")
	if err != nil {
		f.Fatal(err)
	}
	asc, err := mpeg4audio.ParseASC(rawConfig)
	if err != nil {
		f.Fatal(err)
	}
	d, err := heaac.NewDecoder(asc)
	if err != nil {
		f.Fatal(err)
	}
	if pcm, err := d.Decode(packet); err != nil || len(pcm) != 2 || pcm.Frames() != 2048 {
		f.Fatalf("valid PS seed returned %d frames: %v", pcm.Frames(), err)
	}
	if _, err := d.Decode(packet[:len(packet)/2]); err == nil {
		f.Fatal("decoded a truncated PS access unit")
	}
	f.Add(rawConfig, packet)
	f.Add(rawConfig, packet[:len(packet)/2])
	f.Fuzz(func(t *testing.T, rawConfig, packet []byte) {
		asc, err := mpeg4audio.ParseASC(rawConfig)
		if err != nil {
			return
		}
		d, err := heaac.NewDecoder(asc)
		if err != nil {
			return
		}
		// Decode consecutive packets to exercise saved decoder state.
		for range 2 {
			pcm, err := d.Decode(packet)
			if err != nil {
				return
			}
			frames := pcm.Frames()
			if len(pcm) != len(d.PCMFormat().Layout) || frames != 1024 && frames != 2048 {
				t.Fatalf("decoded %d frames in %d-channel PCM", frames, len(pcm))
			}
			for _, plane := range pcm {
				for _, sample := range plane {
					if math.IsNaN(float64(sample)) || math.IsInf(float64(sample), 0) {
						t.Fatalf("non-finite PCM sample %v", sample)
					}
				}
			}
		}
	})
}
