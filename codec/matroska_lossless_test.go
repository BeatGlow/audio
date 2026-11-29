package codec

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestOpenMatroskaPreservesRawPCM(t *testing.T) {
	float64Samples := []float64{1 + 0x1p-40, -0.25, 0.5 + 0x1p-43, -0.75}
	var float64Packet []byte
	for _, sample := range float64Samples {
		float64Packet = binary.LittleEndian.AppendUint64(float64Packet, math.Float64bits(sample))
	}
	for _, tc := range []struct {
		name, id string
		encoding audio.Encoding
		packet   []byte
		want     any
	}{
		{
			"unsigned eight-bit",
			"A_PCM/INT/LIT",
			audio.Encoding{
				Kind: audio.UnsignedPCM,
				Bits: 8,
			},
			[]byte{0, 128, 255, 1},
			audio.Buffer[int32]{{0, 255}, {128, 1}},
		},
		{
			"signed little-endian",
			"A_PCM/INT/LIT",
			audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 24,
			},
			[]byte{0, 0, 0x80, 0x78, 0x56, 0x34, 0xff, 0xff, 0x7f, 0xfe, 0xff, 0xff},
			audio.Buffer[int32]{{-8388608, 8388607}, {0x345678, -2}},
		},
		{
			"signed big-endian",
			"A_PCM/INT/BIG",
			audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 24,
			},
			[]byte{0x80, 0, 0, 0x34, 0x56, 0x78, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xfe},
			audio.Buffer[int32]{{-8388608, 8388607}, {0x345678, -2}},
		},
		{
			"binary32",
			"A_PCM/FLOAT/IEEE",
			audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
			[]byte{0, 0, 0x80, 0xbe, 0, 0, 0, 0x3f, 0, 0, 0x40, 0x3f, 0, 0, 0x80, 0xbf},
			audio.Buffer[float32]{{-0.25, 0.75}, {0.5, -1}},
		},
		{
			"binary64",
			"A_PCM/FLOAT/IEEE",
			audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 64,
			},
			float64Packet,
			audio.Buffer[float64]{{float64Samples[0], float64Samples[2]}, {-0.25, -0.75}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openMatroskaLosslessTest(t, tc.id, tc.encoding.Bits, nil, tc.packet, tc.packet[:len(tc.packet)-1])
			wantFormat := audio.Format{
				RateHz: 48000,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: tc.encoding,
			}
			if got := d.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			block, err := readNativeBlock(d)
			if err != nil || !reflect.DeepEqual(block, tc.want) {
				t.Fatalf("PCM = %+v, error = %v, want %+v", block, err, tc.want)
			}
			if block, err := readNativeBlock(d); !errors.Is(err, io.ErrUnexpectedEOF) || blockFrames(block) != 0 {
				t.Fatalf(
					"partial frame returned %d PCM frames and %v, want unexpected EOF",
					blockFrames(block),
					err,
				)
			}
		})
	}
}

func TestOpenMatroskaPreservesFLACSamples(t *testing.T) {
	// FFmpeg 9.0.2 encoded 16 interleaved signed 16-bit stereo samples at
	// 48 kHz with "-c:a flac -frame_size 16 -compression_level 0".
	// The expected samples below are the original encoder input.
	private, err := hex.DecodeString("664c6143800000220010001000001c00001c0bb802f0000000103d5d895b6a335dd07ff0ff19fe9956ca")
	if err != nil {
		t.Fatal(err)
	}
	packet, err := hex.DecodeString("fff86a18000fa8157d76f7cc20c3c3c3c56106816a84187878784fb2")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		private []byte
	}{
		{
			"native FLAC header",
			private,
		},
		{
			"bare STREAMINFO",
			private[8:],
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openMatroskaLosslessTest(t, "A_FLAC", 16, tc.private, packet, append(bytes.Clone(packet), 0x11))
			wantFormat := audio.Format{
				RateHz: 48000,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 16,
				},
			}
			if got := d.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			block, err := readNativeBlock(d)
			if err != nil || blockFrames(block) != 16 || len(planesAs[int32](block)) != 2 {
				t.Fatalf(
					"decoded %d frames in %d planes, error = %v",
					blockFrames(block),
					len(planesAs[int32](block)),
					err,
				)
			}
			for i := range 16 {
				l, r := planesAs[int32](block)[0][i], planesAs[int32](block)[1][i]
				wantL, wantR := int32(i*500-2600), int32(2100-i*650)
				if l != wantL || r != wantR {
					t.Fatalf("sample %d = (%d, %d), want (%d, %d)", i, l, r, wantL, wantR)
				}
			}
			if block, err := readNativeBlock(d); err == nil || errors.Is(err, io.EOF) || blockFrames(block) != 0 {
				t.Fatalf(
					"FLAC packet with trailing data returned %d frames and %v, want a decoding error",
					blockFrames(block),
					err,
				)
			}
		})
	}
}

func openMatroskaLosslessTest(t *testing.T, id string, bits int, private []byte, packets ...[]byte) nativeBlockDecoder {
	t.Helper()
	rate := binary.BigEndian.AppendUint64(nil, math.Float64bits(48000))
	audio := matroskaPacketTestElement(0xb5, rate)
	audio = append(audio, matroskaPacketTestElement(0x9f, []byte{2})...)
	audio = append(audio, matroskaPacketTestElement(0x6264, []byte{byte(bits)})...)
	fields := matroskaPacketTestElement(0xe1, audio)
	if len(private) != 0 {
		fields = append(fields, matroskaPacketTestElement(0x63a2, private)...)
	}
	track := matroskaPacketTestTrack(1, 2, id, fields)
	var blocks [][]byte
	for i, packet := range packets {
		block := append([]byte{0x81, 0, byte(i), 0x80}, packet...)
		blocks = append(blocks, matroskaPacketTestElement(0xa3, block))
	}
	d, err := openNativeFile(t.Context(), bytes.NewReader(matroskaPacketTestFile(track, blocks...)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return d
}

func planesAs[T audio.Sample](block any) audio.Buffer[T] {
	p, _ := block.(audio.Buffer[T])
	return p
}
