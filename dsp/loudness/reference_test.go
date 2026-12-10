package loudness_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/loudness"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/pcm"
	_ "github.com/BeatGlow/audio/media/container/wave"
)

// Reference checks
//
// Unpack the ITU BS.2217 files (https://www.itu.int/oth/R1102000001),
// including the separately published 8-, 10-, 12-, and 24-channel archives,
// and the EBU loudness test set
// (https://tech.ebu.ch/publications/ebu_loudness_test_set) into their own
// directories. From the module root, run:
//
//	BEATGLOW_ITU_FIXTURES=/path/to/itu BEATGLOW_EBU_FIXTURES=/path/to/ebu \
//	  go test -v -run 'Test(ITU|EBU)ReferenceFiles$' ./dsp/loudness
//
// The tests cover integrated loudness and true peak. Immersive ITU fixtures
// use the published channel order when the WAVE header cannot describe all
// positions.

type referenceCase struct {
	file   string
	want   float64
	layout audio.Layout
}

func TestITUReferenceFiles(t *testing.T) {
	dir := referenceDirectory(t, "BEATGLOW_ITU_FIXTURES")
	// BS.2217-2 file-based integrated targets. The immersive files are
	// separate downloads. Their published plane order supplies geometry
	// for positions that a WAVE speaker mask cannot fully describe.
	layout8 := audio.Layout{
		audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer,
		audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight,
	}
	layout10 := audio.Layout{
		audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer,
		audio.SideLeft, audio.SideRight, audio.TopFrontLeft, audio.TopFrontRight,
		audio.TopBackLeft, audio.TopBackRight,
	}
	layout12 := audio.Layout{
		audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer,
		audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight,
		audio.TopFrontLeft, audio.TopFrontRight, audio.TopBackLeft, audio.TopBackRight,
	}
	layout24 := audio.Layout{
		audio.WideFrontLeft, audio.WideFrontRight, audio.FrontCenter, audio.Subwoofer,
		audio.BackLeft, audio.BackRight, audio.FrontLeftOfCenter, audio.FrontRightOfCenter,
		audio.BackCenter, audio.SecondSubwoofer, audio.SideLeft, audio.SideRight,
		audio.TopFrontLeft, audio.TopFrontRight, audio.TopFrontCenter, audio.TopCenter,
		audio.TopBackLeft, audio.TopBackRight, audio.TopSideLeft, audio.TopSideRight,
		audio.TopBackCenter, audio.BottomFrontCenter, audio.BottomFrontLeft, audio.BottomFrontRight,
	}
	refs := []referenceCase{
		{file: "1770-2_Comp_18LKFS_FrequencySweep.wav", want: -18},
		{file: "1770-2_Comp_AbsGateTest.wav", want: -69.5},
		{file: "1770-2_Comp_RelGateTest.wav", want: -10},
	}
	for _, level := range []int{23, 24} {
		for _, freq := range []int{25, 100, 500, 1000, 2000, 10000} {
			refs = append(refs, referenceCase{
				file: fmt.Sprintf("1770-2_Comp_%dLKFS_%dHz_2ch.wav", level, freq),
				want: -float64(level),
			})
		}
		for _, signal := range []string{
			"ChannelCheckCentre", "ChannelCheckLeft", "ChannelCheckRight",
			"ChannelCheckLs", "ChannelCheckRs", "ChannelCheckLFE", "SummingTest",
		} {
			want := -float64(level)
			if signal == "ChannelCheckLFE" {
				want = math.Inf(-1)
			}
			refs = append(refs, referenceCase{
				file: fmt.Sprintf("1770-2_Comp_%dLKFS_%s.wav", level, signal),
				want: want,
			})
		}
		for _, program := range []string{
			"6ch_VinCntr", "6ch_VinL+R", "6ch_VinL-R-C", "Mono_Voice+Music", "Stereo_VinL+R",
		} {
			refs = append(refs, referenceCase{
				file: fmt.Sprintf("1770-2_Conf_%s-%dLKFS.wav", program, level),
				want: -float64(level),
			})
		}
		for _, layout := range []audio.Layout{layout8, layout10, layout12, layout24} {
			refs = append(refs, referenceCase{
				file:   fmt.Sprintf("1770Conf-%dLKFS-%dchannel.wav", level, len(layout)),
				want:   -float64(level),
				layout: layout,
			})
		}
	}
	for _, ref := range refs {
		t.Run(ref.file, func(t *testing.T) {
			checkIntegrated(t, dir, ref)
		})
	}
}

func TestEBUReferenceFiles(t *testing.T) {
	dir := referenceDirectory(t, "BEATGLOW_EBU_FIXTURES")
	// EBU Tech 3341 Table 1 gives integrated targets for cases 1-8 and
	// true-peak targets for cases 15-23. Case 6 has two WAVE variants.
	integrated := []referenceCase{
		{file: "seq-3341-1-16bit.wav", want: -23},
		{file: "seq-3341-2-16bit.wav", want: -33},
		{file: "seq-3341-3-16bit-v02.wav", want: -23},
		{file: "seq-3341-4-16bit-v02.wav", want: -23},
		{file: "seq-3341-5-16bit-v02.wav", want: -23},
		{file: "seq-3341-6-5channels-16bit.wav", want: -23},
		{file: "seq-3341-6-6channels-WAVEEX-16bit.wav", want: -23},
		{file: "seq-3341-7_seq-3342-5-24bit.wav", want: -23},
		{file: "seq-3341-2011-8_seq-3342-6-24bit-v02.wav", want: -23},
	}
	for _, ref := range integrated {
		t.Run(ref.file, func(t *testing.T) {
			checkIntegrated(t, dir, ref)
		})
	}

	peaks := []referenceCase{
		{file: "seq-3341-15-24bit.wav.wav", want: -6},
		{file: "seq-3341-16-24bit.wav.wav", want: -6},
		{file: "seq-3341-17-24bit.wav.wav", want: -6},
		{file: "seq-3341-18-24bit.wav.wav", want: -6},
		{file: "seq-3341-19-24bit.wav.wav", want: 3},
		{file: "seq-3341-20-24bit.wav.wav", want: 0},
		{file: "seq-3341-21-24bit.wav.wav", want: 0},
		{file: "seq-3341-22-24bit.wav.wav", want: 0},
		{file: "seq-3341-23-24bit.wav.wav", want: 0},
	}
	for _, ref := range peaks {
		t.Run(ref.file, func(t *testing.T) {
			got := measureReference(t, dir, ref)
			if delta := got.TruePeakDBTP - ref.want; !(delta >= -0.4 && delta <= 0.2) {
				t.Errorf("true peak = %.5f dBTP; want %.1f +0.2/-0.4 dBTP", got.TruePeakDBTP, ref.want)
			}
		})
	}
}

func referenceDirectory(t *testing.T, variable string) string {
	t.Helper()
	dir := os.Getenv(variable)
	if dir == "" {
		t.Skipf("set %s to the unpacked reference WAV directory", variable)
	}
	return dir
}

func checkIntegrated(t *testing.T, dir string, ref referenceCase) {
	t.Helper()
	got := measureReference(t, dir, ref)
	if math.IsInf(ref.want, -1) {
		if got.HasIntegrated || !math.IsInf(got.IntegratedLUFS, -1) {
			t.Errorf("integrated = %.5f LUFS; want no integrated loudness", got.IntegratedLUFS)
		}
		return
	}
	if !got.HasIntegrated || !(math.Abs(got.IntegratedLUFS-ref.want) <= 0.1) {
		t.Errorf("integrated = %.5f LUFS; want %.1f +/-0.1 LUFS", got.IntegratedLUFS, ref.want)
	}
}

func measureReference(t *testing.T, dir string, ref referenceCase) loudness.Measurement {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, ref.file))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	decoder, err := media.NewReader[float64](t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := decoder.Close(); err != nil {
			t.Error(err)
		}
	})
	var source audio.Source[float64] = decoder
	if ref.layout != nil {
		if channels := len(decoder.PCMFormat().Layout); channels != len(ref.layout) {
			t.Fatalf("decoded %d channels; expected %d", channels, len(ref.layout))
		}
		source = referenceLayout{Source: source, layout: ref.layout}
	}
	result, err := loudness.Measure(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("integrated %.5f LUFS, true peak %.5f dBTP", result.IntegratedLUFS, result.TruePeakDBTP)
	return result
}

type referenceLayout struct {
	audio.Source[float64]
	layout audio.Layout
}

func (s referenceLayout) PCMFormat() audio.Format {
	format := s.Source.PCMFormat()
	format.Layout = s.layout
	return format
}
