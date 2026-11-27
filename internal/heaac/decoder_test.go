package heaac_test

import (
	"encoding/hex"
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/heaac"
)

func FuzzDecodeAACAccessUnitReturnsFinitePCMOrError(f *testing.F) {
	// ASC and an access unit from the synthetic 44.1 kHz stereo PS fixture.
	config, err := hex.DecodeString("138856e5a54880")
	if err != nil {
		f.Fatal(err)
	}
	packet, err := hex.DecodeString("0126f61956161584834810842c2610139e77999994c3bf83aea2b27a00cccccccccccccccccdd5ee4b2eeeeeef26c57d9637c6774a929896a59314c94d2dc7e42471fde3f41b9ff7fccf01f98fee7f53f99fb4f80e3108f78b5ec160ffb5c00000000000000000000068a85b12da3eea8800de65bed82797924821837bb35019ff7ff3f7fb4d7fff6fffe5ffe3ffe94cfbfffd1fff8fff5fffd7f405be35500f81c2f531fffafef8ff605fff9fdfe23fb4000001c0")
	if err != nil {
		f.Fatal(err)
	}
	asc, err := heaac.ParseASC(config)
	if err != nil {
		f.Fatal(err)
	}
	d, err := heaac.NewDecoder(asc)
	if err != nil {
		f.Fatal(err)
	}
	if pcm, err := d.DecodeAU(packet); err != nil || len(pcm) != 4096 {
		f.Fatalf("valid PS seed returned %d samples: %v", len(pcm), err)
	}
	if _, err := d.DecodeAU(packet[:len(packet)/2]); err == nil {
		f.Fatal("decoded a truncated PS access unit")
	}
	f.Add(config, packet)
	f.Add(config, packet[:len(packet)/2])
	f.Fuzz(func(t *testing.T, config, packet []byte) {
		asc, err := heaac.ParseASC(config)
		if err != nil {
			return
		}
		d, err := heaac.NewDecoder(asc)
		if err != nil {
			return
		}
		// Decode consecutive packets to exercise saved decoder state.
		for range 2 {
			pcm, err := d.DecodeAU(packet)
			if err != nil {
				return
			}
			frames := len(pcm) / d.OutputChannels()
			if len(pcm)%d.OutputChannels() != 0 || frames != 1024 && frames != 2048 {
				t.Fatalf("decoded %d samples in %d-channel PCM", len(pcm), d.OutputChannels())
			}
			for _, sample := range pcm {
				if math.IsNaN(float64(sample)) || math.IsInf(float64(sample), 0) {
					t.Fatalf("non-finite PCM sample %v", sample)
				}
			}
		}
	})
}
