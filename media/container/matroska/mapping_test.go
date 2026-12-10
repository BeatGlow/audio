package matroska_test

import (
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// monoSBR is an AudioSpecificConfig of object type 5 with a 24 kHz core, one
// channel and a 48 kHz SBR rate, which leaves PS unspecified.
var monoSBR = []byte{0x2b, 0x09, 0x88, 0x00}

func identifyAAC(t *testing.T, private []byte, channels int) media.Stream {
	t.Helper()
	s, m := media.Identify("matroska", media.NativeStream{
		ID:      "A_AAC",
		Headers: [][]byte{private},
		Format:  audio.Format{RateHz: 48000, Layout: audio.LayoutFromMask(channels, 0)},
	})
	if m != media.Matched {
		t.Fatalf("no match for %x", private)
	}
	return s
}

// A mono core with SBR widens to two channels only in a track that declares
// two. A track that declares one keeps the mono output.
func TestMonoSBRFollowsTheDeclaredChannels(t *testing.T) {
	asc, err := mpeg4audio.ParseASC(monoSBR)
	if err != nil || !asc.AllowsImplicitPS() || asc.SamplingFrequency != 24000 {
		t.Fatalf("test ASC = %+v, %v", asc, err)
	}
	two := identifyAAC(t, monoSBR, 2)
	if !bytes0(two.Config, monoSBR) || two.TimeBase != 24000 {
		t.Errorf("two channels: config %x, time base %d", two.Config, two.TimeBase)
	}
	one := identifyAAC(t, monoSBR, 1)
	got, err := mpeg4audio.ParseASC(one.Config)
	if err != nil || got.AllowsImplicitPS() || got.SBR != 1 || got.PS != 0 ||
		got.SamplingFrequency != 24000 || got.ExtensionSamplingFrequency != 48000 || got.ChannelConfiguration != 1 {
		t.Errorf("one channel: %+v, %v", got, err)
	}
	if one.TimeBase != 24000 {
		t.Errorf("time base = %d", one.TimeBase)
	}
	// Plain AAC-LC and explicit PS are left alone.
	lc := []byte{0x12, 0x08}
	if s := identifyAAC(t, lc, 1); !bytes0(s.Config, lc) {
		t.Errorf("LC config changed to %x", s.Config)
	}
}

func bytes0(a, b []byte) bool { return string(a) == string(b) }
