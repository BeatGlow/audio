package dts_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
)

func TestXLLDecodesSmoothedFramesAcrossMatroskaPacketBoundaries(t *testing.T) {
	first, firstPCM := xllSmoothingFrame(t, 1)
	second, secondPCM := xllSmoothingFrame(t, 2)
	third, thirdPCM := xllSmoothingFrame(t, 3)
	const split = 5 // Split the following XLL common header.
	packets := [][]byte{
		xllVectorExSSWithSync(append(slices.Clone(first), second[:split]...), 0, 0),
		xllVectorExSSWithSync(append(slices.Clone(second[split:]), third[:split]...), len(second)-split, 0),
		xllVectorExSSWithSync(third[split:], -1, 0),
	}
	decoder, err := dts.NewDecoder(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	checkXLLSmoothingPCM(t, decoder, packets[0], firstPCM)
	damaged := bytes.Clone(packets[1])
	header := len(damaged) - (len(second) - split + split)
	damaged[header+1] ^= 1 // Damage the pending XLL header without touching ExSS.
	if block, err := decoder.Decode(damaged); decodedFrames(block) != 0 || !errors.Is(err, dts.ErrInvalid) {
		t.Fatalf("damaged continuation gave %d frames, %v", decodedFrames(block), err)
	}
	checkXLLSmoothingPCM(t, decoder, packets[1], secondPCM)
	checkXLLSmoothingPCM(t, decoder, packets[2], thirdPCM)
}

func TestXLLSmoothingDelayKeepsPCMDuration(t *testing.T) {
	first, firstPCM := xllSmoothingFrame(t, 5)
	second, secondPCM := xllSmoothingFrame(t, 6)
	third, _ := xllSmoothingFrame(t, 7)
	packets := [][]byte{
		xllVectorExSSWithSync(first, 0, 1),
		xllVectorExSSWithSync(second, 0, 5), // A later sync does not restart the delay.
		xllVectorExSSWithSync(third, 0, 5),
	}
	decoder, err := dts.NewDecoder(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	var muted [6][]int32
	for i := range muted {
		muted[i] = make([]int32, 512)
	}
	checkXLLSmoothingPCM(t, decoder, packets[0], muted)
	checkXLLSmoothingPCM(t, decoder, packets[1], firstPCM)
	checkXLLSmoothingPCM(t, decoder, packets[2], secondPCM)
}

func TestXLLSmoothingStartsAtOffsetInIncompleteFirstFrame(t *testing.T) {
	first, firstPCM := xllSmoothingFrame(t, 8)
	second, secondPCM := xllSmoothingFrame(t, 9)
	const split = 512 // Includes the format headers, but leaves the frame incomplete.
	stale := []byte{0x19, 0x20, 0x04}
	packets := [][]byte{
		xllVectorExSSWithSync(append(slices.Clone(stale), first[:split]...), len(stale), 1),
		xllVectorExSSWithSync(append(slices.Clone(first[split:]), second[:split]...), len(first)-split, 0),
		xllVectorExSSWithSync(second[split:], -1, 0),
	}
	decoder, err := dts.NewDecoder(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	var muted [6][]int32
	for i := range muted {
		muted[i] = make([]int32, 512)
	}
	checkXLLSmoothingPCM(t, decoder, packets[0], muted)
	checkXLLSmoothingPCM(t, decoder, packets[1], firstPCM)
	checkXLLSmoothingPCM(t, decoder, packets[2], secondPCM)
}

func xllSmoothingFrame(t *testing.T, amplitude int) ([]byte, [6][]int32) {
	t.Helper()
	var source [6][]int32
	for ch := range source {
		source[ch] = make([]int32, 512)
		for n := range source[ch] {
			source[ch][n] = int32(amplitude*(ch+1)*(n%31-15) + n/43)
		}
	}
	set := xllLinearSet{
		mask:     0x3f,
		channels: []int{2, 0, 1, 4, 5, 3},
		bits:     24,
		storage:  24,
		entropy:  15,
		common:   true,
	}
	frame, err := dts.ParsePacket(xllLinearVector(source, []xllLinearSet{set}, 0))
	if err != nil {
		t.Fatal(err)
	}
	return frame.XLL, source
}

func checkXLLSmoothingPCM(t *testing.T, d *dts.Decoder, packet []byte, expected [6][]int32) {
	t.Helper()
	block, err := d.Decode(packet)
	if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != len(expected) {
		t.Fatalf(
			"decoded %d samples in %d planes: %v",
			decodedFrames(block),
			len(planesAs[int32](block)),
			err,
		)
	}
	for ch, plane := range expected {
		if !slices.Equal(planesAs[int32](block)[ch], plane) {
			t.Fatalf("channel %d does not match the XLL frame for this packet time", ch)
		}
	}
}
