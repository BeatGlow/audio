package audio_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"
)

// Shared test vectors between int/uint/int32/uint32/int64/uint64
var (
	testSamplesInt32 = audio.Samples[int32]{
		math.MinInt32,
		math.MinInt32 + 1,
		math.MinInt32 + 2,
		0,
		math.MaxInt32 - 3,
		math.MaxInt32 - 2,
		math.MaxInt32 - 1,
		math.MaxInt32,
	}
	testEncodedInt32 = []byte{
		0x80, 0x00, 0x00, 0x00,
		0x80, 0x00, 0x00, 0x01,
		0x80, 0x00, 0x00, 0x02,
		0x00, 0x00, 0x00, 0x00,
		0x7f, 0xff, 0xff, 0xfc,
		0x7f, 0xff, 0xff, 0xfd,
		0x7f, 0xff, 0xff, 0xfe,
		0x7f, 0xff, 0xff, 0xff,
	}
	testSamplesUint32 = audio.Samples[uint32]{
		0, 1, 2, 3,
		math.MaxUint32 - 3,
		math.MaxUint32 - 2,
		math.MaxUint32 - 1,
		math.MaxUint32,
	}
	testEncodedUint32 = []byte{
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x01,
		0x00, 0x00, 0x00, 0x02,
		0x00, 0x00, 0x00, 0x03,
		0xff, 0xff, 0xff, 0xfc,
		0xff, 0xff, 0xff, 0xfd,
		0xff, 0xff, 0xff, 0xfe,
		0xff, 0xff, 0xff, 0xff,
	}
	testSamplesInt64 = audio.Samples[int64]{
		math.MinInt64,
		math.MinInt64 + 1,
		math.MinInt64 + 2,
		0,
		math.MaxInt64 - 3,
		math.MaxInt64 - 2,
		math.MaxInt64 - 1,
		math.MaxInt64,
	}
	testEncodedInt64 = []byte{
		0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01,
		0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfc,
		0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfd,
		0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe,
		0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	}
	testSamplesUint64 = audio.Samples[uint64]{
		0, 1, 2, 3,
		math.MaxUint64 - 3,
		math.MaxUint64 - 2,
		math.MaxUint64 - 1,
		math.MaxUint64,
	}
	testEncodedUint64 = []byte{
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x03,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfc,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfd,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	}
)

func TestInt8(t *testing.T) {
	samples := audio.Samples[int8]{0, 1, 2, 3, -4, -5, -6, -7}
	encoded := []byte{0, 1, 2, 3, 252, 251, 250, 249}
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[int8], len(samples))
		test.Decode(encoded, nil) // doesn't have a byte order
		for i, v := range test {
			if v != samples[i] {
				it.Errorf("expected value %d to decode to %d, got %d", i, samples[i], v)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples))
		samples.Encode(test, nil) // doesn't have a byte order
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestUint8(t *testing.T) {
	samples := audio.Samples[uint8]{0, 1, 2, 3, 252, 253, 254, 255}
	encoded := []byte{0, 1, 2, 3, 252, 253, 254, 255}
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[uint8], len(samples))
		test.Decode(encoded, nil) // doesn't have a byte order
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %#02x, got %#02x", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples))
		samples.Encode(test, nil) // doesn't have a byte order
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestInt16(t *testing.T) {
	samples := audio.Samples[int16]{0, 1, 2, 3, -4, -5, -6, -7}
	encoded := []byte{
		0x00, 0x00,
		0x00, 0x01,
		0x00, 0x02,
		0x00, 0x03,
		0xff, 0xfc,
		0xff, 0xfb,
		0xff, 0xfa,
		0xff, 0xf9,
	}
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[int16], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %d, got %d", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<1)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestUint16(t *testing.T) {
	samples := audio.Samples[uint16]{0, 1, 2, 3, 65532, 65533, 65534, 65535}
	encoded := []byte{
		0x00, 0x00,
		0x00, 0x01,
		0x00, 0x02,
		0x00, 0x03,
		0xff, 0xfc,
		0xff, 0xfd,
		0xff, 0xfe,
		0xff, 0xff,
	}
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[uint16], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %d, got %d", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<1)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestInt32(t *testing.T) {
	samples := testSamplesInt32
	encoded := testEncodedInt32
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[int32], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %d, got %d", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<2)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestUint32(t *testing.T) {
	samples := testSamplesUint32
	encoded := testEncodedUint32
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[uint32], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %d, got %d", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<2)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestInt64(t *testing.T) {
	samples := testSamplesInt64
	encoded := testEncodedInt64
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[int64], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %d, got %d", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<3)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestUint64(t *testing.T) {
	samples := testSamplesUint64
	encoded := testEncodedUint64
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[uint64], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %d, got %d", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<3)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestFloat32(t *testing.T) {
	samples := audio.Samples[float32]{0, 1, 2, 3, -4, -5, -6, -7}
	encoded := []byte{
		0x00, 0x00, 0x00, 0x00,
		0x3f, 0x80, 0x00, 0x00,
		0x40, 0x00, 0x00, 0x00,
		0x40, 0x40, 0x00, 0x00,
		0xc0, 0x80, 0x00, 0x00,
		0xc0, 0xa0, 0x00, 0x00,
		0xc0, 0xc0, 0x00, 0x00,
		0xc0, 0xe0, 0x00, 0x00,
	}
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[float32], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %f, got %f", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<2)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestFloat64(t *testing.T) {
	samples := audio.Samples[float64]{0, 1, 2, 3, -4, -5, -6, -7}
	encoded := []byte{
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x3f, 0xf0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x40, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x40, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xc0, 0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xc0, 0x14, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xc0, 0x18, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xc0, 0x1c, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	t.Run("decode", func(it *testing.T) {
		test := make(audio.Samples[float64], len(samples))
		test.Decode(encoded, binary.BigEndian)
		for i, v := range test {
			if v != samples[i] {
				it.Fatalf("expected values to decode to %f, got %f", samples, test)
			}
		}
	})
	t.Run("encode", func(it *testing.T) {
		test := make([]byte, len(samples)<<3)
		samples.Encode(test, binary.BigEndian)
		for i, v := range test {
			if v != encoded[i] {
				it.Fatalf("expected values to encode to %#02v, got %#02v", encoded, test)
			}
		}
	})
}

func TestInterleave(t *testing.T) {
	test := [][]byte{
		{0, 0, 0, 0},
		{1, 1, 1, 1},
		{2, 2, 2, 2},
		{3, 3, 3, 3},
	}
	want := []byte{
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
	}

	v := make([]byte, 16)
	audio.Interleave(v, test)
	if len(v) != len(want) {
		t.Fatalf("expected %d samples returned, got %d", len(want), len(v))
		return
	}
	for i, s := range want {
		if v[i] != s {
			t.Errorf("expected sample %d to be %#02x, got %#02x", i, s, v[i])
		}
	}
}

func TestInterleaveNil(t *testing.T) {
	var test [][]byte
	if v := audio.Interleave(nil, test); v != nil {
		t.Fatalf("expected Interleave(nil) to return nil, got %#+v", v)
	}
}

func TestInterleaveRejectsInvalidBuffersBeforeWriting(t *testing.T) {
	dst := []byte{9, 9}
	unequal := audio.Buffer[byte]{
		{1, 2},
		{3},
	}
	if got := audio.Interleave(dst, unequal); got != nil {
		t.Fatalf("unequal channel planes returned %v", got)
	}
	stereo := audio.Buffer[byte]{
		{1, 2},
		{3, 4},
	}
	if got := audio.Interleave(dst, stereo); got != nil {
		t.Fatalf("short destination returned %v", got)
	}
	if !bytes.Equal(dst, []byte{9, 9}) {
		t.Fatalf("invalid interleave modified the destination: %v", dst)
	}
}

func TestInterleaveDstNil(t *testing.T) {
	test := [][]byte{
		{0, 0, 0, 0},
		{1, 1, 1, 1},
		{2, 2, 2, 2},
		{3, 3, 3, 3},
	}
	want := []byte{
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
	}

	v := audio.Interleave(nil, test)
	if len(v) != len(want) {
		t.Fatalf("expected %d samples returned, got %d", len(want), len(v))
		return
	}
	for i, s := range want {
		if v[i] != s {
			t.Errorf("expected sample %d to be %#02x, got %#02x", i, s, v[i])
		}
	}
}

func TestDeinterleave(t *testing.T) {
	test := []byte{
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
	}
	want := [][]byte{
		{0, 0, 0, 0},
		{1, 1, 1, 1},
		{2, 2, 2, 2},
		{3, 3, 3, 3},
	}

	v := make([][]byte, 4)
	for i := range 4 {
		v[i] = make([]byte, 4)
	}

	audio.Deinterleave(v, test, 4)
	if len(v) != len(want) {
		t.Fatalf("expected %d buffers returned, got %d", len(want), len(v))
		return
	}
	for c, vs := range want {
		if len(vs) != len(want[c]) {
			t.Errorf("expected channel %d to contain %d samples, got %d", c, len(want[c]), len(vs))
			continue
		}
		for i, s := range want[c] {
			if vs[i] != s {
				t.Errorf("expected sample %d to be %#02x, got %#02x", i, s, vs[i])
			}
		}
	}
}

func TestDeinterleaveMono(t *testing.T) {
	test := []byte{
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
	}
	want := [][]byte{test}

	v := make([][]byte, 1)
	v[0] = make([]byte, 16)
	audio.Deinterleave(v, test, 1)

	if len(v) != len(want) {
		t.Fatalf("expected %d buffers returned, got %d", len(want), len(v))
		return
	}

	if !bytes.Equal(v[0], want[0]) {
		t.Fatalf("expected %#02v, got %#02v", want, v)
	}
}

func TestDeinterleaveNil(t *testing.T) {
	var test []byte
	if v := audio.Deinterleave(nil, test, 0); v != nil {
		t.Fatalf("expected Deinterleave(nil) to return nil, got %#+v", v)
	}
}

func TestDeinterleaveRejectsInvalidBuffersBeforeWriting(t *testing.T) {
	dst := audio.Buffer[byte]{
		{9, 9},
		{9},
	}
	stereo := []byte{1, 2, 3, 4}
	if got := audio.Deinterleave(dst, stereo, -2); got != nil {
		t.Fatalf("negative channel count returned %v", got)
	}
	if got := audio.Deinterleave(dst, stereo[:3], 2); got != nil {
		t.Fatalf("partial frame returned %v", got)
	}
	if got := audio.Deinterleave(dst, stereo, 2); got != nil {
		t.Fatalf("short destination plane returned %v", got)
	}
	if got := audio.Deinterleave(dst[:1], stereo, 2); got != nil {
		t.Fatalf("missing destination plane returned %v", got)
	}
	if !bytes.Equal(dst[0], []byte{9, 9}) || dst[1][0] != 9 {
		t.Fatalf("invalid deinterleave modified the destination: %v", dst)
	}
}

func TestDeinterleaveDstNil(t *testing.T) {
	test := []byte{
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
		0, 1, 2, 3,
	}
	want := [][]byte{
		{0, 0, 0, 0},
		{1, 1, 1, 1},
		{2, 2, 2, 2},
		{3, 3, 3, 3},
	}

	v := audio.Deinterleave(nil, test, 4)
	if len(v) != len(want) {
		t.Fatalf("expected %d buffers returned, got %d", len(want), len(v))
		return
	}
	for c, vs := range want {
		if len(vs) != len(want[c]) {
			t.Errorf("expected channel %d to contain %d samples, got %d", c, len(want[c]), len(vs))
			continue
		}
		for i, s := range want[c] {
			if vs[i] != s {
				t.Errorf("expected sample %d to be %#02x, got %#02x", i, s, vs[i])
			}
		}
	}
}

func TestSampleBitsPerSample(t *testing.T) {
	const intSize = 32 << (^uint(0) >> 63)
	t.Run("int", func(it *testing.T) {
		var test audio.Samples[int]
		if v := test.BitsPerSample(); v != intSize {
			t.Fatalf("expected %T to contain %d bits per sample, got %d", test, intSize, v)
		}
	})
	t.Run("int8", func(it *testing.T) {
		var test audio.Samples[int8]
		if v := test.BitsPerSample(); v != 8 {
			t.Fatalf("expected %T to contain 8 bits per sample, got %d", test, v)
		}
	})
	t.Run("int16", func(it *testing.T) {
		var test audio.Samples[int16]
		if v := test.BitsPerSample(); v != 16 {
			t.Fatalf("expected %T to contain 16 bits per sample, got %d", test, v)
		}
	})
	t.Run("int32", func(it *testing.T) {
		var test audio.Samples[int32]
		if v := test.BitsPerSample(); v != 32 {
			t.Fatalf("expected %T to contain 32 bits per sample, got %d", test, v)
		}
	})
	t.Run("int64", func(it *testing.T) {
		var test audio.Samples[int64]
		if v := test.BitsPerSample(); v != 64 {
			t.Fatalf("expected %T to contain 64 bits per sample, got %d", test, v)
		}
	})
	t.Run("uint", func(it *testing.T) {
		var test audio.Samples[uint]
		if v := test.BitsPerSample(); v != intSize {
			t.Fatalf("expected %T to contain %d bits per sample, got %d", test, intSize, v)
		}
	})
	t.Run("uint8", func(it *testing.T) {
		var test audio.Samples[uint8]
		if v := test.BitsPerSample(); v != 8 {
			t.Fatalf("expected %T to contain 8 bits per sample, got %d", test, v)
		}
	})
	t.Run("uint16", func(it *testing.T) {
		var test audio.Samples[uint16]
		if v := test.BitsPerSample(); v != 16 {
			t.Fatalf("expected %T to contain 16 bits per sample, got %d", test, v)
		}
	})
	t.Run("uint32", func(it *testing.T) {
		var test audio.Samples[uint32]
		if v := test.BitsPerSample(); v != 32 {
			t.Fatalf("expected %T to contain 32 bits per sample, got %d", test, v)
		}
	})
	t.Run("uint64", func(it *testing.T) {
		var test audio.Samples[uint64]
		if v := test.BitsPerSample(); v != 64 {
			t.Fatalf("expected %T to contain 64 bits per sample, got %d", test, v)
		}
	})
	t.Run("float32", func(it *testing.T) {
		var test audio.Samples[float32]
		if v := test.BitsPerSample(); v != 32 {
			t.Fatalf("expected %T to contain 32 bits per sample, got %d", test, v)
		}
	})
	t.Run("float64", func(it *testing.T) {
		var test audio.Samples[float64]
		if v := test.BitsPerSample(); v != 64 {
			t.Fatalf("expected %T to contain 64 bits per sample, got %d", test, v)
		}
	})
}

func TestNamedPCMSamplesCanBeSerializedAndAnalyzed(t *testing.T) {
	type signed16 int16
	type floating32 float32
	t.Run("signed PCM", func(t *testing.T) {
		samples := audio.Samples[signed16]{-16384, -8192}
		checkPCMEncoding(t, samples, []byte{0x00, 0xc0, 0x00, 0xe0})
		if got := samples.ToFloat(nil); !slices.Equal(got, []float64{-0.5, -0.25}) {
			t.Errorf("normalized samples = %v, want [-0.5 -0.25]", got)
		}
	})
	t.Run("floating PCM", func(t *testing.T) {
		samples := audio.Samples[floating32]{0.25, 0.5}
		checkPCMEncoding(t, samples, []byte{0x00, 0x00, 0x80, 0x3e, 0x00, 0x00, 0x00, 0x3f})
		if got := samples.ToComplex(nil); !slices.Equal(got, []complex128{0.25, 0.5}) {
			t.Errorf("complex samples = %v, want [0.25 0.5]", got)
		}
	})
	t.Run("uintptr PCM", func(t *testing.T) {
		midpoint := uintptr(1) << (strconv.IntSize - 1)
		samples := audio.Samples[uintptr]{midpoint, midpoint / 2}
		data := make([]byte, 2*(strconv.IntSize/8))
		data[strconv.IntSize/8-1] = 0x80
		data[len(data)-1] = 0x40
		checkPCMEncoding(t, samples, data)
		if got := samples.ToFloat(nil); !slices.Equal(got, []float64{0, -0.5}) {
			t.Errorf("normalized unsigned samples = %v, want [0 -0.5]", got)
		}
	})
}

func checkPCMEncoding[T audio.Sample](t *testing.T, samples audio.Samples[T], data []byte) {
	t.Helper()
	if got, want := samples.BitsPerSample(), 8*len(data)/len(samples); got != want {
		t.Fatalf("sample width = %d bits, want %d", got, want)
	}
	encoded := make([]byte, len(data))
	samples.Encode(encoded, binary.LittleEndian)
	if !bytes.Equal(encoded, data) {
		t.Errorf("encoded bytes % x, want % x", encoded, data)
	}
	decoded := make(audio.Samples[T], len(samples))
	decoded.Decode(data, binary.LittleEndian)
	if !slices.Equal(decoded, samples) {
		t.Errorf("decoded samples %v, want %v", decoded, samples)
	}
}

// NaturalEncoding gives the encoding that fills every bit of the Go type.
func TestNaturalEncoding(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  audio.Encoding
		want audio.Encoding
	}{
		{"int8", audio.NaturalEncoding[int8](), audio.Encoding{Kind: audio.SignedPCM, Bits: 8}},
		{"int16", audio.NaturalEncoding[int16](), audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		{"int32", audio.NaturalEncoding[int32](), audio.Encoding{Kind: audio.SignedPCM, Bits: 32}},
		{"uint8", audio.NaturalEncoding[uint8](), audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}},
		{"uint16", audio.NaturalEncoding[uint16](), audio.Encoding{Kind: audio.UnsignedPCM, Bits: 16}},
		{"uint32", audio.NaturalEncoding[uint32](), audio.Encoding{Kind: audio.UnsignedPCM, Bits: 32}},
		{"float32", audio.NaturalEncoding[float32](), audio.Encoding{Kind: audio.FloatPCM, Bits: 32}},
		{"float64", audio.NaturalEncoding[float64](), audio.Encoding{Kind: audio.FloatPCM, Bits: 64}},
	} {
		if tc.got != tc.want {
			t.Errorf("NaturalEncoding[%s]() = %+v, want %+v", tc.name, tc.got, tc.want)
		}
	}
}
