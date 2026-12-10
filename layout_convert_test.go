package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"
)

const m3 = minus3dB

var (
	layout30   = Layout{FrontLeft, FrontRight, FrontCenter}
	layout21   = Layout{FrontLeft, FrontRight, BackCenter}
	layout31   = Layout{FrontLeft, FrontRight, FrontCenter, BackCenter}
	layout22   = Layout{FrontLeft, FrontRight, BackLeft, BackRight}
	layout50   = Layout{FrontLeft, FrontRight, FrontCenter, BackLeft, BackRight}
	layout51s  = Layout{FrontLeft, FrontRight, FrontCenter, Subwoofer, SideLeft, SideRight}
	centerOnly = Layout{FrontCenter}
)

var unnormalized = downmix{clev: m3, slev: m3}

func TestDownmixGains(t *testing.T) {
	levels := downmix{clev: 0.5946035575013605, slev: 0.5} // -4.5 and -6 dB.
	for _, tc := range []struct {
		name     string
		d        downmix
		from, to Layout
		want     [][]float64
	}{
		// Clause 6.8.2: Lo = L + clev C + slev Ls, Ro = R + clev C + slev Rs.
		{"3/2 to Lo/Ro", unnormalized, layout50, StereoLayout, [][]float64{
			{1, 0, m3, m3, 0},
			{0, 1, m3, 0, m3},
		}},
		{"3/2 to Lo/Ro, -4.5 and -6 dB", levels, layout50, StereoLayout, [][]float64{
			{1, 0, levels.clev, 0.5, 0},
			{0, 1, levels.clev, 0, 0.5},
		}},
		{"3/1 to Lo/Ro", unnormalized, layout31, StereoLayout, [][]float64{
			{1, 0, m3, m3 * m3},
			{0, 1, m3, m3 * m3},
		}},
		// Clause 6.8.2 mono: (Lo + Ro) at -3 dB = 0.707 L + 0.707 R + C + 0.5 Ls + 0.5 Rs.
		{"3/2 to mono", unnormalized, layout50, MonoLayout, [][]float64{{m3, m3, 1, 0.5, 0.5}}},
		{"2/0 to center", unnormalized, StereoLayout, centerOnly, [][]float64{{m3, m3}}},
		{"5.1 to mono drops LFE", unnormalized, Surround51Layout, MonoLayout, [][]float64{{m3, m3, 1, 0, 0.5, 0.5}}},
		{"mono to 2/0", unnormalized, MonoLayout, StereoLayout, [][]float64{{m3}, {m3}}},
		{"2/0 to 3/2", unnormalized, StereoLayout, layout50, [][]float64{{1, 0}, {0, 1}, {0, 0}, {0, 0}, {0, 0}}},
		{"3/2 to 3/0", unnormalized, layout50, layout30, [][]float64{
			{1, 0, 0, m3, 0},
			{0, 1, 0, 0, m3},
			{0, 0, 1, 0, 0},
		}},
		{"3/2 to 2/1", unnormalized, layout50, layout21, [][]float64{
			{1, 0, m3, 0, 0},
			{0, 1, m3, 0, 0},
			{0, 0, 0, m3, m3},
		}},
		{"2/1 to 2/2", unnormalized, layout21, layout22, [][]float64{
			{1, 0, 0},
			{0, 1, 0},
			{0, 0, m3},
			{0, 0, m3},
		}},
		{"5.1 side to 5.0 back", unnormalized, layout51s, layout50, [][]float64{
			{1, 0, 0, 0, 0, 0},
			{0, 1, 0, 0, 0, 0},
			{0, 0, 1, 0, 0, 0},
			{0, 0, 0, 0, 1, 0},
			{0, 0, 0, 0, 0, 1},
		}},
		{"5.1 to 2.1 keeps LFE", unnormalized, Surround51Layout, StereoSubwooferLayout, [][]float64{
			{1, 0, m3, 0, m3, 0},
			{0, 1, m3, 0, 0, m3},
			{0, 0, 0, 1, 0, 0},
		}},
		// 7.1: each side and back channel go into one surround at -3 dB.
		{"7.1 to 5.1", unnormalized, Surround71Layout, Surround51Layout, [][]float64{
			{1, 0, 0, 0, 0, 0, 0, 0},
			{0, 1, 0, 0, 0, 0, 0, 0},
			{0, 0, 1, 0, 0, 0, 0, 0},
			{0, 0, 0, 1, 0, 0, 0, 0},
			{0, 0, 0, 0, m3, 0, m3, 0},
			{0, 0, 0, 0, 0, m3, 0, m3},
		}},
		{"7.1 to Lo/Ro", unnormalized, Surround71Layout, StereoLayout, [][]float64{
			{1, 0, m3, 0, m3 * m3, 0, m3 * m3, 0},
			{0, 1, m3, 0, 0, m3 * m3, 0, m3 * m3},
		}},
		{"7.1 to mono", unnormalized, Surround71Layout, MonoLayout, [][]float64{
			{m3, m3, 1, 0, 0.5 * m3, 0.5 * m3, 0.5 * m3, 0.5 * m3},
		}},
		{"5.1 back to 7.1", unnormalized, Surround51Layout, Surround71Layout, [][]float64{
			{1, 0, 0, 0, 0, 0},
			{0, 1, 0, 0, 0, 0},
			{0, 0, 1, 0, 0, 0},
			{0, 0, 0, 1, 0, 0},
			{0, 0, 0, 0, 1, 0},
			{0, 0, 0, 0, 0, 1},
			{0, 0, 0, 0, 0, 0},
			{0, 0, 0, 0, 0, 0},
		}},
		{"5.1 side to 7.1", unnormalized, layout51s, Surround71Layout, [][]float64{
			{1, 0, 0, 0, 0, 0},
			{0, 1, 0, 0, 0, 0},
			{0, 0, 1, 0, 0, 0},
			{0, 0, 0, 1, 0, 0},
			{0, 0, 0, 0, 0, 0},
			{0, 0, 0, 0, 0, 0},
			{0, 0, 0, 0, 1, 0},
			{0, 0, 0, 0, 0, 1},
		}},
		{"2/1 to 7.1", unnormalized, layout21, Surround71Layout, [][]float64{
			{1, 0, 0},
			{0, 1, 0},
			{0, 0, 0},
			{0, 0, 0},
			{0, 0, 0},
			{0, 0, 0},
			{0, 0, m3},
			{0, 0, m3},
		}},
		{"7.1 identity", defaultDownmix, Surround71Layout, Surround71Layout, [][]float64{
			{1, 0, 0, 0, 0, 0, 0, 0},
			{0, 1, 0, 0, 0, 0, 0, 0},
			{0, 0, 1, 0, 0, 0, 0, 0},
			{0, 0, 0, 1, 0, 0, 0, 0},
			{0, 0, 0, 0, 1, 0, 0, 0},
			{0, 0, 0, 0, 0, 1, 0, 0},
			{0, 0, 0, 0, 0, 0, 1, 0},
			{0, 0, 0, 0, 0, 0, 0, 1},
		}},
		{"normalized 7.1 to Lo/Ro", defaultDownmix, Surround71Layout, StereoLayout, scaled(1+m3+2*m3*m3, [][]float64{
			{1, 0, m3, 0, m3 * m3, 0, m3 * m3, 0},
			{0, 1, m3, 0, 0, m3 * m3, 0, m3 * m3},
		})},
		// Clause 6.8.1 normalization: the Lo/Ro worst case is 1/2.414.
		{"normalized Lo/Ro", defaultDownmix, layout50, StereoLayout, scaled(1+2*m3, [][]float64{
			{1, 0, m3, m3, 0},
			{0, 1, m3, 0, m3},
		})},
		{"identity", defaultDownmix, Surround51Layout, Surround51Layout, [][]float64{
			{1, 0, 0, 0, 0, 0},
			{0, 1, 0, 0, 0, 0},
			{0, 0, 1, 0, 0, 0},
			{0, 0, 0, 1, 0, 0},
			{0, 0, 0, 0, 1, 0},
			{0, 0, 0, 0, 0, 1},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.d.gains(tc.from, tc.to)
			if err != nil {
				t.Fatal(err)
			}
			if !gainsEqual(got, tc.want) {
				t.Fatalf("gains\n%v\nwant\n%v", got, tc.want)
			}
		})
	}
}

func TestDownmixNormalizationFactor(t *testing.T) {
	// Clause 6.8.2 quotes 0.4143 (-7.65 dB) for Lo/Ro, from coefficients
	// rounded to 0.707. Coefficients must be accurate to 0.25 dB.
	lo, err := defaultDownmix.gains(layout50, StereoLayout)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(20*math.Log10(lo[0][0]/0.4143)) > 0.25 {
		t.Errorf("Lo/Ro scale %v, want 0.4143", lo[0][0])
	}
}

func TestConvertLayoutRejects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, to Layout
	}{
		{"back pair without side partner", Layout{FrontLeft, FrontRight, SideLeft, SideRight, BackLeft}, StereoLayout},
		{"single surround with two pairs", Layout{FrontLeft, FrontRight, BackCenter, BackLeft, BackRight, SideLeft, SideRight}, StereoLayout},
		{"height channel", Layout{FrontLeft, FrontRight, TopFrontLeft}, StereoLayout},
		{"left without right", Layout{FrontLeft}, StereoLayout},
		{"mono with surround", Layout{FrontCenter, BackCenter}, StereoLayout},
		{"single and pair surround", Layout{FrontLeft, FrontRight, BackCenter, BackLeft, BackRight}, StereoLayout},
		{"discrete channel", Layout{"AUX0"}, StereoLayout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := defaultDownmix.gains(tc.from, tc.to); !errors.Is(err, ErrFormat) {
				t.Fatalf("err %v, want ErrFormat", err)
			}
		})
	}
}

func TestConvertLayoutMixesSamples(t *testing.T) {
	// One 5.0 frame: L 0.2, R -0.1, C 0.4, Ls 0.3, Rs 0.
	frame := []float32{0.2, -0.1, 0.4, 0.3, 0}
	var raw bytes.Buffer
	if err := binary.Write(&raw, binary.LittleEndian, frame); err != nil {
		t.Fatal(err)
	}
	f := Format{RateHz: 48000, Layout: layout50, Encoding: Encoding{Kind: FloatPCM, Bits: 32}}
	src, err := NewRawSource[float32](&raw, f, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := ConvertLayout(src, StereoLayout)
	if err != nil {
		t.Fatal(err)
	}
	out := Buffer[float32]{make([]float32, 1), make([]float32, 1)}
	if n, err := mixed.ReadFrames(out); n != 1 || (err != nil && !errors.Is(err, io.EOF)) {
		t.Fatalf("read %d frames: %v", n, err)
	}
	scale := 1 + 2*m3
	wantL := (0.2 + m3*0.4 + m3*0.3) / scale
	wantR := (-0.1 + m3*0.4) / scale
	if math.Abs(float64(out[0][0])-wantL) > 1e-6 || math.Abs(float64(out[1][0])-wantR) > 1e-6 {
		t.Fatalf("got %v %v, want %v %v", out[0][0], out[1][0], wantL, wantR)
	}
}

func TestConvertLayoutSameLayoutPassesThrough(t *testing.T) {
	for _, layout := range []Layout{StereoLayout, Surround51Layout, Surround71Layout} {
		f := Format{RateHz: 48000, Layout: layout, Encoding: Encoding{Kind: FloatPCM, Bits: 32}}
		src, err := NewRawSource[float32](bytes.NewReader(nil), f, binary.LittleEndian)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ConvertLayout(src, slices.Clone(layout))
		if err != nil {
			t.Fatalf("%v: %v", layout, err)
		}
		if got != src {
			t.Fatalf("%v: got a new source, want the input", layout)
		}
	}
}

// Reordering moves each channel to its place in the output layout, heights included.
func TestConvertLayoutReorders(t *testing.T) {
	from := Layout{FrontLeft, FrontRight, TopFrontLeft}
	to := Layout{TopFrontLeft, FrontLeft, FrontRight}
	frame := []float32{0.25, -0.5, 0.75}
	var raw bytes.Buffer
	if err := binary.Write(&raw, binary.LittleEndian, frame); err != nil {
		t.Fatal(err)
	}
	f := Format{RateHz: 48000, Layout: from, Encoding: Encoding{Kind: FloatPCM, Bits: 32}}
	src, err := NewRawSource[float32](&raw, f, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := ConvertLayout(src, to)
	if err != nil {
		t.Fatal(err)
	}
	out := Buffer[float32]{make([]float32, 1), make([]float32, 1), make([]float32, 1)}
	if n, err := mixed.ReadFrames(out); n != 1 || (err != nil && !errors.Is(err, io.EOF)) {
		t.Fatalf("read %d frames: %v", n, err)
	}
	if out[0][0] != 0.75 || out[1][0] != 0.25 || out[2][0] != -0.5 {
		t.Fatalf("got %v, want [[0.75] [0.25] [-0.5]]", out)
	}
}

func scaled(scale float64, m [][]float64) [][]float64 {
	for _, row := range m {
		for i := range row {
			row[i] /= scale
		}
	}
	return m
}

func gainsEqual(a, b [][]float64) bool {
	if len(a) != len(b) {
		return false
	}
	for r := range a {
		if len(a[r]) != len(b[r]) {
			return false
		}
		for c := range a[r] {
			if math.Abs(a[r][c]-b[r][c]) > 1e-12 {
				return false
			}
		}
	}
	return true
}
