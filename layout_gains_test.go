package audio_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

// layoutSource is a source that carries only a format.
type layoutSource struct{ format audio.Format }

func (s layoutSource) PCMFormat() audio.Format                       { return s.format }
func (s layoutSource) ReadFrames(audio.Buffer[float32]) (int, error) { return 0, nil }

// A caller that probes with CanConvertLayout or LayoutGains must get the same
// answer ConvertLayout gives, or negotiation picks layouts it cannot play.
func TestLayoutGains_AgreesWithConvertLayout(t *testing.T) {
	heights := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.TopFrontLeft}
	for _, tc := range []struct {
		name     string
		from, to audio.Layout
		ok       bool
	}{
		{"equal", audio.StereoLayout, audio.StereoLayout, true},
		{"reorder", audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}, audio.Layout{audio.FrontCenter, audio.FrontLeft, audio.FrontRight}, true},
		{"5.1 to stereo", audio.Surround51Layout, audio.StereoLayout, true},
		{"7.1 to 5.1", audio.Surround71Layout, audio.Surround51Layout, true},
		{"heights rejected", heights, audio.StereoLayout, false},
		{"heights to heights", heights, audio.Layout{audio.FrontRight, audio.FrontLeft, audio.TopFrontLeft}, true},
		{"empty to empty", nil, nil, true},
		{"empty to stereo", nil, audio.StereoLayout, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := audio.CanConvertLayout(tc.from, tc.to); got != tc.ok {
				t.Fatalf("CanConvertLayout = %v, want %v", got, tc.ok)
			}
			gains, gerr := audio.LayoutGains(tc.from, tc.to)
			src := layoutSource{audio.Format{RateHz: 48000, Layout: tc.from, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}}
			out, cerr := audio.ConvertLayout[float32](src, tc.to)
			if !tc.ok {
				if !errors.Is(gerr, audio.ErrFormat) || !errors.Is(cerr, audio.ErrFormat) {
					t.Fatalf("LayoutGains err %v, ConvertLayout err %v, want ErrFormat", gerr, cerr)
				}
				return
			}
			if gerr != nil || cerr != nil {
				t.Fatalf("LayoutGains err %v, ConvertLayout err %v, want none", gerr, cerr)
			}
			if len(gains) != len(tc.to) {
				t.Fatalf("%d rows, want %d", len(gains), len(tc.to))
			}
			for _, row := range gains {
				if len(row) != len(tc.from) {
					t.Fatalf("row of %d gains, want %d", len(row), len(tc.from))
				}
			}
			if !slices.Equal(out.PCMFormat().Layout, tc.to) {
				t.Fatalf("converted layout %v, want %v", out.PCMFormat().Layout, tc.to)
			}
		})
	}
}

// Downmixing must scale gains so that full-scale input on every channel
// cannot sum past full scale in any output channel.
func TestLayoutGains_NormalizesSoFullScaleCannotClip(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, to audio.Layout
	}{
		{"5.1 to stereo", audio.Surround51Layout, audio.StereoLayout},
		{"5.1 to mono", audio.Surround51Layout, audio.MonoLayout},
		{"7.1 to stereo", audio.Surround71Layout, audio.StereoLayout},
		{"7.1 to 5.1", audio.Surround71Layout, audio.Surround51Layout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gains, err := audio.LayoutGains(tc.from, tc.to)
			if err != nil {
				t.Fatal(err)
			}
			for o, row := range gains {
				var sum float64
				for _, g := range row {
					if g < 0 {
						t.Fatalf("output %d has negative gain %v", o, g)
					}
					sum += g
				}
				if sum > 1+1e-9 {
					t.Errorf("output %d (%s) gains sum to %v, want at most 1", o, tc.to[o], sum)
				}
			}
		})
	}
}
