package dts_test

import (
	"errors"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dts"
)

func TestXLLRestoresNonzeroScalableLSBsInSpeakerOrder(t *testing.T) {
	for _, tc := range []struct {
		name            string
		fixed           int
		widths, reduces [6]int
		msb, lsb        [6]int32
	}{
		{
			name:   "variable split with unequal widths",
			widths: [6]int{2, 4, 0, 1, 3, 2},
			msb:    [6]int32{4, 16, 1, 2, 8, 4},
			lsb:    [6]int32{1, 1, 1, 1, 1, 1},
		},
		{
			name:   "fixed three-bit split",
			fixed:  3,
			widths: [6]int{3, 3, 3, 3, 3, 3},
			msb:    [6]int32{8, 8, 8, 8, 8, 8},
			lsb:    [6]int32{1, 1, 1, 1, 1, 1},
		},
		{
			name:    "authoring adjustment retains the carry bit",
			widths:  [6]int{3, 3, 0, 1, 2, 4},
			reduces: [6]int{2, 1, 0, 0, 2, 0},
			msb:     [6]int32{16, 8, 1, 2, 8, 16},
			lsb:     [6]int32{4, 2, 1, 1, 4, 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields [6]xllVectorLSB
			for ch := range fields {
				fields[ch] = xllVectorLSB{
					width:  tc.widths[ch],
					adjust: tc.reduces[ch],
					salt:   ch,
				}
			}
			packet, msbs := xllScalableVector(fields, tc.fixed, false)
			decoder, err := dts.NewDecoder(packet)
			if err != nil {
				t.Fatalf("open scalable XLL: %v", err)
			}
			format := decoder.PCMFormat()
			if format.Encoding != (audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 24,
			}) || format.RateHz != 48000 {
				t.Fatalf("format = %+v, want 24-bit 48 kHz PCM", format)
			}
			for range 2 {
				block, err := decoder.Decode(packet)
				if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != 6 {
					t.Fatalf(
						"decode scalable XLL: %d samples in %d planes, %v",
						decodedFrames(block),
						len(planesAs[int32](block)),
						err,
					)
				}
				for ch, plane := range planesAs[int32](block) {
					promotion := int32(1)
					if ch >= 2 {
						promotion = 64 // The C/Ls/Rs/LFE set is 18-bit.
					}
					for i, sample := range plane {
						want := (msbs[ch][i]*tc.msb[ch] + int32(fields[ch].code(i))*tc.lsb[ch]) * promotion
						if sample != want {
							t.Fatalf("speaker %s, sample %d = %d, want %d", format.Layout[ch], i, sample, want)
						}
					}
				}
			}
		})
	}
}

func TestXLLRejectsScalableTailWithWrongExtent(t *testing.T) {
	packet, _ := xllScalableVector([6]xllVectorLSB{{width: 2}, {width: 3}}, 0, true)
	decoder, err := dts.NewDecoder(packet)
	if err == nil {
		block, decodeErr := decoder.Decode(packet)
		if decodedFrames(block) != 0 {
			t.Fatalf("damaged LSB extent produced %d samples", decodedFrames(block))
		}
		err = decodeErr
	}
	if !errors.Is(err, dts.ErrInvalid) {
		t.Fatalf("wrong LSB extent: %v, want invalid frame", err)
	}
}

type xllVectorLSB struct {
	width, adjust, salt int
}

func (l xllVectorLSB) code(index int) int {
	return (3*index + index/11 + l.salt) & (1<<l.width - 1)
}

func xllScalableVector(lsbs [6]xllVectorLSB, fixed int, badExtent bool) ([]byte, [6][]int32) {
	var msbs [6][]int32
	for ch := range msbs {
		msbs[ch] = make([]int32, 512)
		for i := range msbs[ch] {
			msbs[ch][i] = int32((ch+1)*(i%13-8) + i/128)
		}
	}
	sets := []xllLinearSet{
		{
			mask:        0x06,
			channels:    []int{0, 1},
			bits:        24,
			storage:     24,
			entropy:     9,
			common:      true,
			permutation: []int{1, 0},
			lsbs:        []xllVectorLSB{lsbs[0], lsbs[1]},
			badExtent:   badExtent,
		},
		{
			mask:        0x39,
			channels:    []int{2, 4, 5, 3},
			bits:        18,
			storage:     24,
			entropy:     9,
			permutation: []int{3, 0, 2, 1},
			lsbs:        []xllVectorLSB{lsbs[2], lsbs[4], lsbs[5], lsbs[3]},
		},
	}
	return xllLinearVector(msbs, sets, fixed), msbs
}
