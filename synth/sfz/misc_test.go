package sfz

import (
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestOffModeLoad(t *testing.T) {
	cases := []struct {
		name string
		sfz  string
		mode synth.OffMode
		time float64
	}{
		{"default", `<region> sample=a.wav`, synth.OffModeFast, 0},
		{"fast", `<region> sample=a.wav off_mode=fast off_time=1`, synth.OffModeFast, 0},
		{"normal", `<region> sample=a.wav off_mode=normal`, synth.OffModeNormal, 0},
		{"time", `<region> sample=a.wav off_mode=time off_time=0.25`, synth.OffModeTime, 0.25},
		{"time default", `<group> off_mode=time <region> sample=a.wav`, synth.OffModeTime, 0.006},
		{"unknown", `<region> sample=a.wav off_mode=bogus`, synth.OffModeFast, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, tc.sfz)
			if rs[0].OffMode != tc.mode || rs[0].OffTime != tc.time {
				t.Errorf("OffMode, OffTime = %v, %v; want %v, %v", rs[0].OffMode, rs[0].OffTime, tc.mode, tc.time)
			}
			if info.Unsupported["off_mode"] != 0 || info.Unsupported["off_time"] != 0 {
				t.Errorf("unsupported: %v", info.Unsupported)
			}
		})
	}
}

func TestPitchIsTune(t *testing.T) {
	rs, _ := regions(t, `<region> sample=a.wav pitch=25 transpose=1`)
	if rs[0].Tune != 125 {
		t.Errorf("Tune = %v, want 125", rs[0].Tune)
	}
}

func TestSetCCLoad(t *testing.T) {
	wt, info := load(t, files(`<control> set_cc7=127 set_cc11=64 set_hdcc1=0.25 set_cc11=0 set_cc200=5 set_cc10=x
<region> sample=a.wav`), LoadOptions{})
	want := []synth.ControllerValue{{Controller: 7, Value: 1}, {Controller: 11, Value: 0}, {Controller: 1, Value: 0.25}}
	if got := wt.Presets[0].Controllers; !reflect.DeepEqual(got, want) {
		t.Errorf("Controllers = %+v, want %+v", got, want)
	}
	if info.Unsupported["set_cc"] != 1 || info.Invalid["set_cc10"] != 1 {
		t.Errorf("unsupported %v invalid %v", info.Unsupported, info.Invalid)
	}
}
