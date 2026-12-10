package mpeg4audio_test

import (
	"testing"

	"github.com/BeatGlow/audio/internal/mpeg4audio"
)

// BenchmarkParseASC parses the AudioSpecificConfig of the common AAC
// profiles: plain LC, 5.1 LC, explicit HE-AAC and explicit HE-AAC v2.
func BenchmarkParseASC(b *testing.B) {
	for _, c := range []struct {
		name string
		asc  []byte
		sbr  int
	}{
		{"lc-stereo-44100", []byte{0x12, 0x10}, -1},
		{"lc-51-48000", []byte{0x11, 0xb0}, -1},
		{"he-aac", []byte{0x2b, 0x12, 0x08, 0x00}, 1},
		{"he-aac-v2", []byte{0xeb, 0x0a, 0x08, 0x00}, 1},
	} {
		b.Run(c.name, func(b *testing.B) {
			a, err := mpeg4audio.ParseASC(c.asc)
			if err != nil {
				b.Fatal(err)
			}
			if a.ObjectType != 2 || a.SBR != c.sbr {
				b.Fatalf("object type %d, SBR %d", a.ObjectType, a.SBR)
			}
			b.SetBytes(int64(len(c.asc)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := mpeg4audio.ParseASC(c.asc); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
