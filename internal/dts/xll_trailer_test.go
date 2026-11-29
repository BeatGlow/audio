package dts_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
)

func TestDTSXTrailerPreservesCompatibleBedPCM(t *testing.T) {
	var source [6][]int32
	for ch := range source {
		source[ch] = make([]int32, 512)
		for i := range source[ch] {
			source[ch][i] = int32((ch + 1) * (i%17 - 8) * 19)
		}
	}
	bed := xllMultiSetVector(source, 16, 16)
	frame, err := dts.ParsePacket(bed)
	if err != nil {
		t.Fatal(err)
	}
	bedDecoder, err := dts.NewDecoder(bed)
	if err != nil {
		t.Fatal(err)
	}
	want, err := bedDecoder.Decode(bed)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		magic []byte
	}{
		{
			"known trailer",
			[]byte{2, 0, 8, 0x50},
		},
		{
			"unrecognized trailer",
			[]byte{2, 0, 8, 0x51},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xll := append(slices.Clone(frame.XLL), tc.magic...)
			// The post-NAVI payload is bounded by the XLL common header.
			// The bed decoder only consumes the NAVI-indexed segments.
			xll = append(xll, make([]byte, 20)...)
			xllTestSetBits(xll, 49, 16, len(xll)-1)
			headerEnd := (int(xll[4]&15)<<4 | int(xll[5]>>4)) + 1
			xllTestWriteCRC(xll[4:headerEnd])
			packet := xllVectorExSS(xll)
			decoder, err := dts.NewDecoder(packet)
			if tc.magic[3] == 0x51 {
				if !errors.Is(err, dts.ErrInvalid) {
					t.Fatalf("unrecognized trailer opened with %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := decoder.Decode(packet)
			if err != nil || decodedFrames(got) != decodedFrames(want) || len(planesAs[int32](got)) != len(planesAs[int32](want)) {
				t.Fatalf(
					"compatible bed has %d frames and %d channels: %v",
					decodedFrames(got),
					len(planesAs[int32](got)),
					err,
				)
			}
			for ch, plane := range planesAs[int32](got) {
				if !slices.Equal(plane, planesAs[int32](want)[ch]) {
					t.Fatalf("channel %d differs from the standalone bed", ch)
				}
			}
		})
	}
}

func TestXLLFrameAlignmentBytesDoNotChangePCM(t *testing.T) {
	var source [6][]int32
	for ch := range source {
		source[ch] = make([]int32, 512)
	}
	packet := xllMultiSetVector(source, 16, 16)
	frame, err := dts.ParsePacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	xll := slices.Clone(frame.XLL)
	xll[len(xll)-1] = 0xa7
	packet = xllVectorExSS(xll)
	decoder, err := dts.NewDecoder(packet)
	if err != nil {
		t.Fatal(err)
	}
	block, err := decoder.Decode(packet)
	if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != 6 {
		t.Fatalf(
			"decoded %d frames of %d channels: %v",
			decodedFrames(block),
			len(planesAs[int32](block)),
			err,
		)
	}
	for ch, plane := range planesAs[int32](block) {
		if !slices.Equal(plane, source[ch]) {
			t.Errorf("channel %d: alignment bytes changed silent PCM", ch)
		}
	}
}
