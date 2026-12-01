package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

var (
	pcmS16 = audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: 16,
	}
	pcmS24 = audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: 24,
	}
	pcmU8 = audio.Encoding{
		Kind: audio.UnsignedPCM,
		Bits: 8,
	}
	pcmU32 = audio.Encoding{
		Kind: audio.UnsignedPCM,
		Bits: 32,
	}
	pcmF32 = audio.Encoding{
		Kind: audio.FloatPCM,
		Bits: 32,
	}
	pcmF64 = audio.Encoding{
		Kind: audio.FloatPCM,
		Bits: 64,
	}
)

type bufferedPCM[T audio.Sample] struct {
	format  audio.Format
	samples audio.Buffer[T]
	offset  int
}

func (s *bufferedPCM[T]) PCMFormat() audio.Format { return s.format }

func (s *bufferedPCM[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	n := min(dst.Frames(), s.samples.Frames()-s.offset)
	end := s.offset + n
	for ch, plane := range dst {
		copy(plane, s.samples[ch][s.offset:end])
	}
	s.offset = end
	if n < dst.Frames() {
		return n, io.EOF
	}
	return n, nil
}

func monoPCM(encoding audio.Encoding) audio.Format {
	return audio.Format{
		RateHz:   48000,
		Layout:   audio.Layout{audio.Mono},
		Encoding: encoding,
	}
}

func assertEncoding[T, U audio.Sample](t *testing.T, from, to audio.Encoding, input []U, want []T) {
	t.Helper()
	source := &bufferedPCM[U]{
		format:  monoPCM(from),
		samples: audio.Buffer[U]{input},
	}
	converted, err := audio.ConvertSource[T](source, to)
	if err != nil {
		t.Fatal(err)
	}
	if got := converted.PCMFormat(); !got.Equal(monoPCM(to)) {
		t.Fatalf("format = %+v, want %+v", got, monoPCM(to))
	}
	converted.PCMFormat().Layout[0] = "corrupted"
	source.format.Layout[0] = "corrupted"
	if got := converted.PCMFormat().Layout[0]; got != audio.Mono {
		t.Fatalf("layout changed to %q", got)
	}
	dst := make([]T, len(want)+1)
	dst[len(want)] = 7
	n, err := converted.ReadFrames(audio.Buffer[T]{dst})
	if n != len(want) || !errors.Is(err, io.EOF) || !slices.Equal(dst[:n], want) || dst[len(want)] != 7 {
		t.Fatalf("read %d frames (%v) into %v, want %v and untouched suffix", n, err, dst, want)
	}
}

func TestConvertSourceUsesValidBitsAndPCMAmplitude(t *testing.T) {
	type sample24 int32
	pcmS32 := audio.Encoding{Kind: audio.SignedPCM, Bits: 32}
	for _, tc := range []struct {
		name  string
		check func(*testing.T)
	}{
		{
			"right-justified 24-bit samples",
			func(t *testing.T) {
				assertEncoding(
					t,
					pcmS24,
					pcmF32,
					[]sample24{-8388608, -4194304, 0, 4194304, 8388607},
					[]float32{-1, -.5, 0, .5, 1 - 1.0/8388608},
				)
			},
		},
		{
			"24-bit and 32-bit samples share storage but scale by valid depth",
			func(t *testing.T) {
				assertEncoding(t, pcmS24, pcmS32,
					[]int32{-8388608, -1, 0, 1, 8388607},
					[]int32{math.MinInt32, -256, 0, 256, math.MaxInt32 - 255})
				assertEncoding(t, pcmS32, pcmS24,
					[]int32{math.MinInt32, -128, -127, 127, 128, math.MaxInt32},
					[]int32{-8388608, -1, 0, 0, 1, 8388607})
			},
		},
		{
			"integer narrowing rounds signed ties",
			func(t *testing.T) {
				assertEncoding(
					t,
					pcmS24,
					pcmS16,
					[]int32{-8388608, -128, -127, 127, 128, 8388607},
					[]int16{-32768, -1, 0, 0, 1, 32767},
				)
			},
		},
		{
			"signed and unsigned integer encodings share the same amplitude",
			func(t *testing.T) {
				assertEncoding(t, audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 8,
				}, pcmU8,
					[]int8{-128, -1, 0, 1, 127}, []uint8{0, 127, 128, 129, 255})
			},
		},
		{
			"unsigned midpoint represents silence",
			func(t *testing.T) {
				assertEncoding(
					t,
					pcmU32,
					pcmF64,
					[]uint32{0, 1 << 31, math.MaxUint32},
					[]float64{-1, 0, 1 - 1.0/(1<<31)},
				)
			},
		},
		{
			"floating input saturates and handles nonfinite values",
			func(t *testing.T) {
				assertEncoding(
					t,
					pcmF64,
					pcmU8,
					[]float64{math.Inf(-1), -1.0 / 256, math.NaN(), 1.0 / 256, math.Inf(1)},
					[]uint8{0, 127, 128, 129, 255},
				)
			},
		},
		{
			"floating output retains headroom",
			func(t *testing.T) {
				assertEncoding(
					t,
					pcmF64,
					pcmF32,
					[]float64{-3, math.Inf(-1), math.Inf(1), 4},
					[]float32{-3, float32(math.Inf(-1)), float32(math.Inf(1)), 4},
				)
			},
		},
	} {
		t.Run(tc.name, tc.check)
	}
}

func TestConvertSourceRoundsAndSaturatesAtEveryEvenDepth(t *testing.T) {
	for bits := 8; bits <= 32; bits += 2 {
		t.Run(strconv.Itoa(bits)+" bits", func(t *testing.T) {
			midpoint := int64(1) << (bits - 1)
			tie := 0.5 / float64(midpoint)
			input := []float64{-1.25, -tie, -tie / 2, math.NaN(), tie / 2, tie, 1.25}
			signed := audio.Encoding{Kind: audio.SignedPCM, Bits: bits}
			assertEncoding(t, pcmF64, signed, input,
				[]int32{int32(-midpoint), -1, 0, 0, 0, 1, int32(midpoint - 1)})
			unsigned := audio.Encoding{Kind: audio.UnsignedPCM, Bits: bits}
			silence := uint32(midpoint)
			assertEncoding(t, pcmF64, unsigned, input,
				[]uint32{0, silence - 1, silence, silence, silence, silence + 1, uint32(2*midpoint - 1)})
		})
	}
}

func TestRegisteredDecoderKeepsUnsigned32BitCodesAcrossReads(t *testing.T) {
	const magic = "TEST-U32-PCM"
	audio.Register(audio.Registration{
		Name:  magic,
		Probe: audio.PrefixProbe(len(magic), func(p []byte) bool { return string(p) == magic }),
		OpenDecoder: func(_ context.Context, r io.Reader, _ audio.DecodeConfig) (audio.DecodeBackend, error) {
			if _, err := io.CopyN(io.Discard, r, int64(len(magic))); err != nil {
				return audio.DecodeBackend{}, err
			}
			return audio.DecodeBackend{
				Format: monoPCM(pcmU32),
				Read: func() (any, error) {
					var codes [3]int32
					if err := binary.Read(r, binary.LittleEndian, &codes); err != nil {
						return nil, err
					}
					return audio.Buffer[int32]{codes[:]}, io.EOF
				},
				Close: func() error { return nil },
			}, nil
		},
	})
	input := []byte(magic)
	for _, value := range []uint32{0, 1 << 31, math.MaxUint32} {
		input = binary.LittleEndian.AppendUint32(input, value)
	}
	source, err := audio.NewDecoder[uint32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	first := audio.Buffer[uint32]{{3}}
	rest := audio.Buffer[uint32]{{3, 3, 3}}
	if n, err := source.ReadFrames(first); n != 1 || err != nil || first[0][0] != 0 {
		t.Fatalf("first read = %v, %d, %v", first, n, err)
	}
	if n, err := source.ReadFrames(rest); n != 2 || !errors.Is(err, io.EOF) || !slices.Equal(rest[0], []uint32{1 << 31, math.MaxUint32, 3}) {
		t.Fatalf("final read = %v, %d, %v", rest, n, err)
	}
}

func TestMapChannelsRoutesAndMixesUsingTheSourceEncoding(t *testing.T) {
	t.Run("reorder duplicate silence and weighted unsigned output", func(t *testing.T) {
		source := &bufferedPCM[uint8]{
			format: audio.Format{
				RateHz: 48000,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: pcmU8,
			},
			samples: audio.Buffer[uint8]{{0, 128, 255}, {255, 129, 255}},
		}
		layout := audio.Layout{
			audio.FrontRight,
			audio.FrontLeft,
			audio.BackLeft,
			audio.Subwoofer,
			audio.Mono,
		}
		matrix := [][]float64{{0, 1}, {1, 0}, {1, 0}, {0, 0}, {.5, 1}}
		mapped, err := audio.MapChannels(source, layout, matrix)
		if err != nil {
			t.Fatal(err)
		}
		layout[0], matrix[0][1] = "changed", 0
		if got := mapped.PCMFormat().Layout[0]; got != audio.FrontRight {
			t.Fatalf("right plane label changed to %q", got)
		}
		dst := audio.Buffer[uint8]{{0, 0, 0, 7}, {0, 0, 0}, {0, 0, 0}, {0, 0, 0}, {0, 0, 0}}
		want := audio.Buffer[uint8]{{255, 129, 255, 7}, {0, 128, 255}, {0, 128, 255}, {128, 128, 128}, {191, 129, 255}}
		n, err := mapped.ReadFrames(dst)
		if n != 3 || err != nil || !slices.EqualFunc(dst, want, slices.Equal[[]uint8]) {
			t.Fatalf("read %d frames (%v) into %v, want %v", n, err, dst, want)
		}
	})

	t.Run("disconnected nonfinite samples leave float headroom intact", func(t *testing.T) {
		source := &bufferedPCM[float64]{
			format: audio.Format{
				RateHz: 48000,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: pcmF64,
			},
			samples: audio.Buffer[float64]{{.5, -.5}, {math.NaN(), math.Inf(1)}},
		}
		mapped, err := audio.MapChannels(source, audio.Layout{
			audio.Mono,
			audio.Subwoofer,
		}, [][]float64{{-4, 0}, {0, .5}})
		if err != nil {
			t.Fatal(err)
		}
		dst := audio.Buffer[float64]{{0, 0}, {0, 0}}
		n, err := mapped.ReadFrames(dst)
		if n != 2 || err != nil || !slices.Equal(dst[0], []float64{-2, 2}) || !math.IsNaN(dst[1][0]) || !math.IsInf(dst[1][1], 1) {
			t.Fatalf("read %d frames (%v) into %v", n, err, dst)
		}
	})
}

func TestPCMAdaptersKeepSeekAndDurationForMappedMedia(t *testing.T) {
	source, err := audio.NewRawSource[uint8](
		bytes.NewReader([]byte{128, 255, 0}),
		monoPCM(pcmU8),
		binary.LittleEndian,
	)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := audio.MapChannels(source, audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
	}, [][]float64{{1}, {1}})
	if err != nil {
		t.Fatal(err)
	}
	converted, err := audio.ConvertSource[int16](mapped, pcmS16)
	if err != nil {
		t.Fatal(err)
	}
	seeker, canSeek := converted.(audio.FrameSeeker)
	durationSource, hasDuration := converted.(audio.DurationSource)
	if !canSeek || !hasDuration {
		t.Fatalf("adapted source lacks seek (%v) or duration (%v)", canSeek, hasDuration)
	}
	if duration, known := durationSource.Duration(); duration != 62500*time.Nanosecond || !known {
		t.Fatalf("duration = %v, %v", duration, known)
	}
	if err := seeker.SeekFrame(2); err != nil {
		t.Fatal(err)
	}
	dst := audio.Buffer[int16]{{7, 7}, {7, 7}}
	want := audio.Buffer[int16]{{-32768, 7}, {-32768, 7}}
	n, err := converted.ReadFrames(dst)
	if n != 1 || !errors.Is(err, io.EOF) || !slices.EqualFunc(dst, want, slices.Equal[[]int16]) {
		t.Fatalf("read %d frames (%v) into %v, want %v", n, err, dst, want)
	}
}

func TestPCMAdaptersRejectInvalidEncodingOrChannelMatrix(t *testing.T) {
	source := &bufferedPCM[int16]{
		format:  monoPCM(pcmS16),
		samples: audio.Buffer[int16]{{7}},
	}
	if _, err := audio.ConvertSource[int16](source, pcmS24); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("invalid output encoding returned %v", err)
	}
	for _, tc := range []struct {
		name   string
		matrix [][]float64
	}{
		{
			"missing rows",
			nil,
		},
		{
			"missing columns",
			[][]float64{{}},
		},
		{
			"infinite gain",
			[][]float64{{math.Inf(1)}},
		},
		{
			"NaN gain",
			[][]float64{{math.NaN()}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := audio.MapChannels(source, source.format.Layout, tc.matrix); !errors.Is(err, audio.ErrFormat) {
				t.Fatalf("invalid matrix returned %v", err)
			}
		})
	}
	invalid := &bufferedPCM[int16]{format: monoPCM(pcmS24)}
	if _, err := audio.ConvertSource[int16](invalid, pcmS24); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("invalid no-op conversion returned %v", err)
	}
	if _, err := audio.MapChannels(invalid, invalid.format.Layout, [][]float64{{1}}); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("invalid identity map returned %v", err)
	}
}
