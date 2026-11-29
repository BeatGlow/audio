package dts_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dts"
)

// xllMatrixVector emits four lower channels and two independent surrounds.
// The stored PCM and coefficient words are chosen independently of the decoder.
func xllMatrixVector(applied bool, scale, precision int) ([]byte, [6][]int32) {
	var stored [6][]int32
	for ch := range stored {
		stored[ch] = make([]int32, 512)
		for i := range stored[ch] {
			stored[ch][i] = int32(13*(ch+1)*(i%35-17) + 9*(i/22) - 11*ch)
		}
	}
	front := xllLinearSet{
		mask:         0x27,
		channels:     []int{2, 0, 1, 3},
		bits:         precision,
		storage:      24,
		entropy:      15,
		common:       true,
		hierarchical: true,
	}
	rest := xllLinearSet{
		mask:           0x18,
		channels:       []int{4, 5},
		bits:           precision,
		storage:        24,
		entropy:        15,
		hierarchical:   true,
		downmixApplied: applied,
		// Destination order C, L, R, LFE. Each row is one scale
		// followed by signed coefficients for Ls and Rs.
		downmix: []int{
			0x1d9, 0x1d9, 0,
			0x1d9, 0x1c9, 0x0b5,
			scale, 0, 0x1d9,
			0x1d9, 0, 0,
		},
	}
	if precision == 24 {
		return xllLinearVector(stored, []xllLinearSet{front, rest}, 0), stored
	}
	front.lsbs = []xllVectorLSB{{
		width: 2,
		salt:  2,
	}, {width: 2}, {
		width: 2,
		salt:  1,
	}, {
		width: 2,
		salt:  3,
	}}
	rest.lsbs = []xllVectorLSB{{
		width: 2,
		salt:  4,
	}, {
		width: 2,
		salt:  5,
	}}
	packet := xllLinearVector(stored, []xllLinearSet{front, rest}, 0)
	for ch, plane := range stored {
		bits := xllVectorLSB{
			width: 2,
			salt:  ch,
		}
		for i := range plane {
			plane[i] = plane[i]<<2 | int32(bits.code(i))
		}
	}
	return packet, stored
}

func TestIndependentXLLDownmixRestoresOriginalPCM(t *testing.T) {
	wantFormat := audio.Format{
		RateHz: 48000,
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		},
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
			audio.FrontCenter,
			audio.Subwoofer,
			audio.SideLeft,
			audio.SideRight,
		},
	}
	for _, tc := range []struct {
		name      string
		applied   bool
		precision int
		scale     int
		digest    string
	}{
		{
			"reverses applied matrix",
			true,
			24,
			0x1d9,
			"aabde0b0ff998245b9e1479ae691d8ca6ad0e92ea8c8ca1197bfc626f138ae5a",
		},
		{
			"keeps source samples when matrix is advisory",
			false,
			24,
			0x1d9,
			"",
		},
		{
			"reverses matrix at 18-bit scalable precision",
			true,
			18,
			0x1d9,
			"777e15cf38ebc342e395e4bb6da1186569208b2c1d3222a1c16e8bd097739235",
		},
		{
			"reverses differing destination scales",
			true,
			24,
			0x1f1,
			"1638f036b750e5ff34a6539621382e6fb9f562af2a17e73e968b2b506bb3858c",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet, stored := xllMatrixVector(tc.applied, tc.scale, tc.precision)
			decoder, err := dts.NewDecoder(packet)
			if err != nil {
				t.Fatalf("open hierarchical XLL: %v", err)
			}
			if got := decoder.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			block, err := decoder.Decode(packet)
			if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != len(stored) {
				t.Fatalf(
					"decode returned %d frames, %d planes, %v",
					decodedFrames(block),
					len(planesAs[int32](block)),
					err,
				)
			}
			if !tc.applied {
				for ch, plane := range planesAs[int32](block) {
					for i, got := range plane {
						if want := stored[ch][i]; got != want {
							t.Fatalf("speaker %s sample %d = %d, want %d", wantFormat.Layout[ch], i, got, want)
						}
					}
				}
				return
			}
			// The independently generated oracle encodes the same public
			// packet as FFmpeg 9.0.2 s24le, in FL FR FC LFE SL SR order.
			pcm := make([]byte, 0, decodedFrames(block)*len(stored)*3)
			for i := range decodedFrames(block) {
				for _, plane := range planesAs[int32](block) {
					v := plane[i]
					pcm = append(pcm, byte(v), byte(v>>8), byte(v>>16))
				}
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); got != tc.digest {
				t.Fatalf("six restored 24-bit planes have SHA-256 %s, want %s", got, tc.digest)
			}
		})
	}
}

func TestIndependentXLLDownmixRejectsNegativeScale(t *testing.T) {
	packet, _ := xllMatrixVector(true, 0x0d9, 24)
	if _, err := dts.NewDecoder(packet); !errors.Is(err, dts.ErrUnsupported) {
		t.Fatalf("open applied hierarchical XLL with a negative scale: %v, want unsupported", err)
	}
}

func TestXLLScaledDownmixClipsAtOutputPrecision(t *testing.T) {
	var source [6][]int32
	for ch := range source {
		source[ch] = make([]int32, 512)
	}
	source[0][0], source[0][1] = 30000, -30000
	source[4][0], source[4][1] = -30000, 30000
	source[4][2], source[4][3] = 35000, -35000
	front := xllLinearSet{
		mask:         0x27,
		channels:     []int{2, 0, 1, 3},
		bits:         18,
		storage:      24,
		entropy:      18,
		hierarchical: true,
		lsbs:         []xllVectorLSB{{width: 2}, {width: 2}, {width: 2}, {width: 2}},
	}
	surround := xllLinearSet{
		mask:           0x18,
		channels:       []int{4, 5},
		bits:           18,
		storage:        24,
		entropy:        18,
		hierarchical:   true,
		downmixApplied: true,
		lsbs:           []xllVectorLSB{{width: 2}, {width: 2}},
		downmix:        []int{0x1d9, 0, 0, 0x1d9, 0x1d9, 0, 0x1d9, 0, 0, 0x1d9, 0, 0},
	}
	packet := xllLinearVector(source, []xllLinearSet{front, surround}, 0)
	decoder, err := dts.NewDecoder(packet)
	if err != nil {
		t.Fatal(err)
	}
	block, err := decoder.Decode(packet)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int32{1<<23 - 1, -1 << 23} {
		if got := planesAs[int32](block)[0][i]; got != want {
			t.Errorf("front left sample %d = %d, want %d", i, got, want)
		}
		if got := planesAs[int32](block)[4][i+2]; got != want {
			t.Errorf("side left sample %d = %d, want %d", i+2, got, want)
		}
	}
}

func TestXLLPrimaryCompatibilityMatrixPreservesFullPCM(t *testing.T) {
	var source [6][]int32
	for ch := range source {
		source[ch] = make([]int32, 512)
		for n := range source[ch] {
			source[ch][n] = int32((n%31-15)*(ch+3)*33 + (n/68)*(ch+1)*19)
		}
	}
	set := xllLinearSet{
		mask:          0x3f,
		channels:      []int{2, 0, 1, 4, 5, 3},
		bits:          24,
		storage:       24,
		entropy:       15,
		common:        true,
		hierarchical:  true,
		primaryMatrix: true,
		downmix:       []int{0x1c9, 0x1c9, 0x1df, 0, 0, 0x1df, 0x1c9, 0, 0, 0x1c9, 0, 0},
	}
	for _, tc := range []struct {
		name    string
		applied bool
	}{
		{
			"advisory compatibility matrix",
			false,
		},
		{
			"embedded compatibility matrix",
			true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set.downmixApplied = tc.applied
			packet := xllLinearVector(source, []xllLinearSet{set}, 0)
			decoder, err := dts.NewDecoder(packet)
			if err != nil {
				t.Fatal(err)
			}
			block, err := decoder.Decode(packet)
			if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != len(source) {
				t.Fatalf(
					"decoded %d frames in %d planes: %v",
					decodedFrames(block),
					len(planesAs[int32](block)),
					err,
				)
			}
			for ch, plane := range planesAs[int32](block) {
				for i, got := range plane {
					if want := source[ch][i]; got != want {
						t.Fatalf("channel %d sample %d: got %d want %d", ch, i, got, want)
					}
				}
			}
		})
	}
}
