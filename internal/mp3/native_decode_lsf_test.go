package mp3_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/mp3"
)

func TestLayerIIIPCMDecoderKeepsEightKilohertzMixedAudioAligned(t *testing.T) {
	// Synthetic 32 kb/s mono frames with spectral lines on both sides of
	// the 8 kHz mixed-block coding boundary and nonzero long scalefactors.
	// The same payload moves through normal, start, short, and stop windows.
	prefix := [...]string{
		"ffe348c4000298e314a00842fc54bffe7cbff7f45f7ffe40",
		"ffe348c4000298e314a161080054bffe7cbff7f45f7ffe40",
		"ffe348c4000298e314a1a1080054bffe7cbff7f45f7ffe40",
		"ffe348c4000298e314a1e1080054bffe7cbff7f45f7ffe40",
		"ffe348c4000298e314a00842fc54bffe7cbff7f45f7ffe40",
	}
	var decoder mp3.LayerIIIPCMDecoder
	var audio [5 * 576]float32
	for i, value := range prefix {
		var frame [288]byte
		copy(frame[:], nativeFrameBytes(t, value))
		info, err := decoder.DecodeFrameSized(frame[:], audio[i*576:(i+1)*576], 0)
		if err != nil {
			t.Fatalf("decode frame %d: %v", i, err)
		}
		if info.Version != 0 || info.Samples != 576 || info.SampleRate != 8000 || info.Channels != 1 || info.Bytes != len(frame) {
			t.Fatalf("unexpected MPEG-2.5 frame information: %+v", info)
		}
	}
	// FFmpeg float PCM probes on these self-contained frames.
	for _, reference := range []struct {
		index int
		value float64
	}{
		{700, -0.1074377298},
		{1152, 0.0909214541},
		{1337, 0.1309875995},
		{1544, 0.0152708972},
		{1960, 0.0116613675},
		{2137, -0.1416501552},
		{2457, -0.0736399963},
	} {
		got := float64(audio[reference.index])
		if !(math.Abs(got-reference.value) <= 2e-7) {
			t.Errorf("PCM[%d] = %.10f, want %.10f", reference.index, got, reference.value)
		}
	}
}

func TestLayerIIIPCMDecoderAppliesOnlyLegalLSFIntensityPositions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		prefix    string
		rightGain float64
	}{
		{
			name:      "position 2 reconstructs the right channel",
			prefix:    "fff38050000034158c0004217e00700335200842fcff9010",
			rightGain: math.Exp2(-0.25),
		},
		{
			name:   "all ones in a two bit partition disables intensity",
			prefix: "fff38050000034158c0004217e00700335200842fcff9018",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var decoder mp3.LayerIIIPCMDecoder
			var frame [208]byte
			copy(frame[:], nativeFrameBytes(t, tc.prefix))
			var samples [2 * 576]float32
			info, err := decoder.DecodeFrameSized(frame[:], samples[:], 0)
			if err != nil {
				t.Fatal(err)
			}
			if info.Version != 2 || info.Samples != 576 || info.SampleRate != 22050 || info.Channels != 2 || info.Bytes != len(frame) {
				t.Fatalf("unexpected MPEG-2 frame information: %+v", info)
			}
			if left := float64(samples[844]); !(math.Abs(left-(-0.0435206071)) <= 2e-7) {
				t.Fatalf("left PCM = %.10f, want -0.0435206071", left)
			}
			for i := 0; i < len(samples); i += 2 {
				want := float64(samples[i]) * tc.rightGain
				if got := float64(samples[i+1]); !(math.Abs(got-want) <= 2e-7) {
					t.Fatalf("right PCM[%d] = %.10f, want %.10f", i/2, got, want)
				}
			}
		})
	}
}

func TestLayerIIIPCMDecoderUsesDefaultLSFIntensityAboveLastCodedBand(t *testing.T) {
	// The right channel carries data in long scalefactor band 20 with
	// transmitted position 2. Band 21 has no transmitted position and
	// must use position zero to reconstruct the left-coded line in both
	// channels. The control frame codes that line in both channels.
	const implicit = "fff3805000045e298c0004217e09640319580842fc" +
		"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffe4" +
		"00000000017fffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff40"
	const explicit = "fff3800000045e298c0004217e0a1c5319940842fc" +
		"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffe4" +
		"00000000017fffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff5ffffc80"
	decode := func(prefix string) [1152]float32 {
		t.Helper()
		var decoder mp3.LayerIIIPCMDecoder
		var frame [208]byte
		copy(frame[:], nativeFrameBytes(t, prefix))
		var samples [1152]float32
		if _, err := decoder.DecodeFrameSized(frame[:], samples[:], 0); err != nil {
			t.Fatal(err)
		}
		return samples
	}

	implicitPCM, explicitPCM := decode(implicit), decode(explicit)
	var rightPeak float64
	for i, want := range explicitPCM {
		got := float64(implicitPCM[i])
		if !(math.Abs(got-float64(want)) <= 2e-7) {
			t.Fatalf("PCM[%d] = %.10f, want %.10f", i, got, want)
		}
		if i%2 == 1 {
			rightPeak = max(rightPeak, math.Abs(got))
		}
	}
	if rightPeak < 0.01 {
		t.Fatalf("right peak = %g, expected an audible signal", rightPeak)
	}
}
