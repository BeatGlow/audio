package dts_test

import (
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

func TestXLLRestoresNonzeroPairwiseChannelsBeforeJoiningLSBs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scalable bool
	}{{"unsplit PCM", false}, {"scalable PCM", true}} {
		t.Run(tc.name, func(t *testing.T) {
			packet, want := xllPairwiseVector(tc.scalable)
			decoder, err := dts.NewDecoder(packet)
			if err != nil {
				t.Fatal(err)
			}
			format := decoder.PCMFormat()
			wantFormat := pcmformat.Format{
				RateHz: 48000, Encoding: pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: 24},
				Layout: pcmformat.ChannelLayout{pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter, pcmformat.LFE, pcmformat.SideLeft, pcmformat.SideRight},
			}
			if !format.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", format, wantFormat)
			}
			for range 2 {
				block, err := decoder.Decode(packet)
				if err != nil || block.Frames() != 512 || len(block.Int32) != len(want) {
					t.Fatalf("decoded %d samples in %d channels, %v", block.Frames(), len(block.Int32), err)
				}
				for ch, plane := range block.Int32 {
					for i, sample := range plane {
						if sample != want[ch][i] {
							t.Fatalf("speaker %s sample %d = %d, want %d", format.Layout[ch], i, sample, want[ch][i])
						}
					}
				}
			}
		})
	}
}

func xllPairwiseVector(scalable bool) ([]byte, [6][]int32) {
	set := xllLinearSet{
		mask: 0x3f, channels: []int{2, 0, 1, 4, 5, 3}, bits: 24, storage: 24, entropy: 9,
		permutation: []int{2, 1, 5, 0, 4, 3}, pairwise: []int{5, -7, -64},
	}
	inputs := [...]int32{-10, -7, -4, -3, -1, 0, 1, 3, 4, 7, 10}
	// Each row gives the expected correction to the target in native speaker
	// order. In particular, +2.5 rounds to +3 and -2.5 rounds to -2.
	corrections := [3][len(inputs)]int32{
		{-6, -4, -2, -2, -1, 0, 1, 2, 3, 4, 6},
		{9, 6, 4, 3, 1, 0, -1, -3, -3, -6, -9},
		{80, 56, 32, 24, 8, 0, -8, -24, -32, -56, -80},
	}
	var coded, want [6][]int32
	for ch := range coded {
		coded[ch] = make([]int32, 512)
		want[ch] = make([]int32, 512)
	}
	for p, pair := range [3][2]int{{1, 0}, {3, 2}, {5, 4}} {
		basis, target := pair[0], pair[1]
		for i := range coded[basis] {
			k := (i + p*3) % len(inputs)
			coded[basis][i] = inputs[k]
			coded[target][i] = int32((p+1)*(i%11-5) + i/128)
			want[basis][i] = coded[basis][i]
			want[target][i] = coded[target][i] + corrections[p][k]
		}
	}
	if scalable {
		for _, ch := range set.channels {
			width := 1 + ch%3
			field := xllVectorLSB{width: width, salt: ch}
			set.lsbs = append(set.lsbs, field)
			for n, msb := range want[ch] {
				want[ch][n] = msb*(1<<width) + int32(field.code(n))
			}
		}
	}
	return xllLinearVector(coded, []xllLinearSet{set}, 0), want
}
