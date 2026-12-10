package sfz

import (
	"testing"
	"testing/fstest"
)

// stereoFiles has a stereo file whose channels differ: the left holds
// 16384 and the right -16384 for 4 frames.
func stereoFiles(sfz string) fstest.MapFS {
	fsys := files(sfz)
	fsys["st.wav"] = &fstest.MapFile{Data: wavBytes(8000, 2, []int16{16384, -16384, 16384, -16384, 16384, -16384, 16384, -16384})}
	return fsys
}

func TestStereoSampleKeepsBothChannels(t *testing.T) {
	wt, info := load(t, stereoFiles("<region> sample=st.wav\n<region> sample=st.wav key=1"), LoadOptions{})
	rs := wt.Presets[0].Regions
	if len(wt.Samples) != 2 || info.Samples != 1 || info.SampleFrames != 8 {
		t.Fatalf("%d samples, info %+v", len(wt.Samples), info)
	}
	r := rs[0]
	if !r.Stereo || r.Width != 1 {
		t.Fatalf("region %+v, want stereo at width 1", r)
	}
	l, rt := wt.Samples[r.Sample].Data, wt.Samples[r.SampleRight].Data
	if len(l) != 4 || len(rt) != 4 || l[0] != 0.5 || rt[0] != -0.5 {
		t.Errorf("left %v right %v", l, rt)
	}
	if rs[1].Sample != r.Sample || rs[1].SampleRight != r.SampleRight {
		t.Errorf("a repeated file is decoded again: %+v", rs[1])
	}
	if len(info.Unsupported) != 0 {
		t.Errorf("unsupported %v", info.Unsupported)
	}
}

func TestStereoWidth(t *testing.T) {
	for _, tc := range []struct {
		name, sfz string
		stereo    bool
		width     float64
	}{
		{"default", "sample=st.wav", true, 1},
		// sfzformat.com width: ARIA does not clamp the range, so 250 stays
		// 2.5.
		{"half", "sample=st.wav width=50", true, 0.5},
		{"mono mix", "sample=st.wav width=0", true, 0},
		{"swapped", "sample=st.wav width=-100", true, -1},
		{"not clamped", "sample=st.wav width=250", true, 2.5},
		{"negative not clamped", "sample=st.wav width=-250", true, -2.5},
		// The loader's own guard, documented: -1000 to 1000 percent.
		{"guard", "sample=st.wav width=5000", true, 10},
		{"mono sample", "sample=a.wav width=50", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wt, info := load(t, stereoFiles("<region> "+tc.sfz), LoadOptions{})
			r := wt.Presets[0].Regions[0]
			if r.Stereo != tc.stereo || r.Width != tc.width {
				t.Errorf("stereo %v width %v, want %v %v", r.Stereo, r.Width, tc.stereo, tc.width)
			}
			if len(info.Approximated) != 0 {
				t.Errorf("approximated %v", info.Approximated)
			}
			if _, ok := info.Unsupported["width"]; ok {
				t.Errorf("width reported unsupported")
			}
		})
	}
}
