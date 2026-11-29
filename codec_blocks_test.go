package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio"
)

func TestOpenReportsThePCMAvailableToPlayback(t *testing.T) {
	stereo := audio.StereoLayout
	mono := audio.MonoLayout
	surround := audio.Surround51Layout
	aacMP4, err := os.ReadFile("testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	const precise = 1.0000000000000002
	f64 := binary.LittleEndian.AppendUint64(nil, math.Float64bits(precise))
	f64 = binary.LittleEndian.AppendUint64(f64, math.Float64bits(-2))
	for _, tc := range []struct {
		name   string
		data   []byte
		format audio.Format
		frames int64
		check  func(*testing.T, any)
	}{
		{
			"FLAC mono",
			waveformFLAC(t),
			streamFormat(16000, mono, audio.SignedPCM, 16),
			16384,
			func(t *testing.T, block any) {
				if block.(audio.Block[int32])[0][0] != 8192 {
					t.Fatal("FLAC lost its right-justified sample")
				}
			},
		},
		{
			"WAVE float64",
			extensibleStereoWAVE(f64, 3, 3),
			streamFormat(48000, stereo, audio.FloatPCM, 64),
			1,
			func(t *testing.T, block any) {
				if block.(audio.Block[float64])[0][0] != precise || block.(audio.Block[float64])[1][0] != -2 {
					t.Fatal("WAVE narrowed or clipped native float64 PCM")
				}
			},
		},
		{
			"AIFC float64",
			blockAIFC(precise, -2),
			streamFormat(48000, stereo, audio.FloatPCM, 64),
			1,
			func(t *testing.T, block any) {
				if block.(audio.Block[float64])[0][0] != precise || block.(audio.Block[float64])[1][0] != -2 {
					t.Fatal("AIFC narrowed or clipped native float64 PCM")
				}
			},
		},
		{
			"ALAC stereo",
			waveformALAC(t),
			streamFormat(44100, stereo, audio.SignedPCM, 16),
			0,
			nil,
		},
		{
			"MP3 stereo",
			waveformMP3Fixture(t, "mp3-left-44100.mp3"),
			streamFormat(44100, stereo, audio.FloatPCM, 32),
			0,
			nil,
		},
		{
			"AAC MP4 mono",
			aacMP4,
			streamFormat(48000, mono, audio.SignedPCM, 16),
			0,
			nil,
		},
		{
			"AAC ADTS mono",
			waveformADTS(t, aacMP4),
			streamFormat(48000, mono, audio.SignedPCM, 16),
			0,
			nil,
		},
		{
			"Matroska surround PCM",
			waveformMatroskaPCM(t),
			streamFormat(48000, surround, audio.SignedPCM, 16),
			0,
			func(t *testing.T, block any) {
				if block.(audio.Block[int32])[0][0] != 0 || block.(audio.Block[int32])[5][0] != 16384 {
					t.Fatal("Matroska rear-right signal moved to another speaker")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			switch tc.format.Encoding {
			case (audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			}):
				checkNativeBlocks[float32](t, tc.data, tc.format, tc.frames, tc.check)
			case (audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 64,
			}):
				checkNativeBlocks[float64](t, tc.data, tc.format, tc.frames, tc.check)
			default:
				checkNativeBlocks[int32](t, tc.data, tc.format, tc.frames, tc.check)
			}
		})
	}
}

func checkNativeBlocks[T audio.Sample](t *testing.T, data []byte, expected audio.Format, expectedFrames int64, check func(*testing.T, any)) {
	t.Helper()
	decoder, err := audio.NewDecoderContext[T](t.Context(), bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if format := decoder.PCMFormat(); !format.Equal(expected) {
		t.Fatalf("format = %+v, want %+v", format, expected)
	}
	var frames int64
	for {
		block, err := decoder.NextBlock()
		if err == io.EOF {
			break
		}
		if err != nil || block.Frames() == 0 {
			t.Fatalf("read %d frames, error %v", block.Frames(), err)
		}
		if frames == 0 && check != nil {
			check(t, block)
		}
		frames += int64(block.Frames())
	}
	if frames == 0 || expectedFrames > 0 && frames != expectedFrames {
		t.Fatalf("decoded %d frames, expected %d", frames, expectedFrames)
	}
	if counts, ok := decoder.(audio.FrameCounter); ok {
		if declared, known := counts.FrameCount(); known && declared != frames {
			t.Fatalf("frame count = %d, decoded %d", declared, frames)
		}
	}
}

func TestDecoderSourcePreservesPendingFramesAndSeeksAtNativeRate(t *testing.T) {
	data := alacTestWAV([][]int32{{0, 128, 255, 32, 64}}, 8)
	reader := bytes.NewReader(data)
	decoder, err := audio.NewDecoderContext[uint8](t.Context(), reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	source, err := audio.SourceFromDecoder[float64](decoder, audio.Encoding{
		Kind: audio.FloatPCM,
		Bits: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantFormat := streamFormat(48000, audio.Layout{audio.Mono}, audio.FloatPCM, 64)
	if got := source.PCMFormat(); !got.Equal(wantFormat) {
		t.Fatalf("source format = %+v, want %+v", got, wantFormat)
	}
	out := audio.Buffer[float64]{make(audio.Samples[float64], 2)}
	if n, err := source.ReadFrames(out); n != 2 || err != nil || !slices.Equal(out[0], []float64{-1, 0}) {
		t.Fatalf("first read = %v, %d frames, %v", out, n, err)
	}
	if n, err := source.ReadFrames(out); n != 2 || err != nil || !slices.Equal(out[0], []float64{127.0 / 128, -0.75}) {
		t.Fatalf("second read = %v, %d frames, %v", out, n, err)
	}
	seeker, ok := source.(audio.TimeSeeker)
	if !ok {
		t.Fatal("seekable WAVE did not expose its exact timeline")
	}
	if actual, err := seeker.SeekTime(45 * time.Microsecond); actual != 41667*time.Nanosecond || err != nil {
		t.Fatalf("seek returned %v, %v", actual, err)
	}
	duration, known := source.(audio.DurationSource).Duration()
	if !known || duration != 104167*time.Nanosecond {
		t.Fatalf("duration = %v, %v", duration, known)
	}
	out[0] = make(audio.Samples[float64], 5)
	n, err := source.ReadFrames(out)
	if n != 3 || !errors.Is(err, io.EOF) || !slices.Equal(out[0][:n], []float64{127.0 / 128, -0.75, -0.5}) {
		t.Fatalf("read after seek = %v, %d frames, %v", out, n, err)
	}
	sequential, err := audio.NewDecoderContext[uint8](t.Context(), struct{ io.Reader }{bytes.NewReader(data)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sequential.Close() })
	if _, ok := sequential.(audio.FrameSeeker); ok {
		t.Fatal("nonseekable WAVE advertised frame seeking")
	}
}

func streamFormat(rate int, layout audio.Layout, kind audio.Kind, depth int) audio.Format {
	return audio.Format{
		RateHz: rate,
		Layout: layout,
		Encoding: audio.Encoding{
			Kind: kind,
			Bits: depth,
		},
	}
}

func blockAIFC(left, right float64) []byte {
	order := binary.BigEndian
	data := append([]byte("FORM"), 0, 0, 0, 0)
	data = append(data, "AIFCCOMM"...)
	data = order.AppendUint32(data, 22)
	data = order.AppendUint16(data, 2)
	data = order.AppendUint32(data, 1)
	data = order.AppendUint16(data, 64)
	data = append(data, 0x40, 0x0e, 0xbb, 0x80, 0, 0, 0, 0, 0, 0) // 48000 in 80-bit extended precision.
	data = append(data, "fl64SSND"...)
	data = order.AppendUint32(data, 24)
	data = order.AppendUint64(data, 0)
	data = order.AppendUint64(data, math.Float64bits(left))
	data = order.AppendUint64(data, math.Float64bits(right))
	order.PutUint32(data[4:], uint32(len(data)-8))
	return data
}

func BenchmarkReadyDecoderSource(b *testing.B) {
	const channels, frames = 2, 128 << 10
	samples := [][]int32{make([]int32, frames), make([]int32, frames)}
	for i := range frames {
		samples[0][i], samples[1][i] = int32(i&32767), -int32(i&32767)
	}
	data := alacTestWAV(samples, 16)
	b.Run("native signed 16-bit", func(b *testing.B) {
		benchmarkReadyDecoderRead[int16](b, data, audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 16,
		})
	})
	b.Run("float32 conversion", func(b *testing.B) {
		benchmarkReadyDecoderRead[float32](b, data, audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		})
	})
}

func benchmarkReadyDecoderRead[T audio.Sample](b *testing.B, data []byte, encoding audio.Encoding) {
	const frames = 512
	decoder, err := audio.NewDecoderContext[int32](b.Context(), bytes.NewReader(data), nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = decoder.Close() })
	source, err := audio.SourceFromDecoder[T](decoder, encoding)
	if err != nil {
		b.Fatal(err)
	}
	seeker := source.(audio.TimeSeeker)
	out := audio.Buffer[T]{make(audio.Samples[T], frames), make(audio.Samples[T], frames)}
	if _, err := source.ReadFrames(out); err != nil {
		b.Fatal(err)
	}
	if _, err := seeker.SeekTime(0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(4 * frames)
	for b.Loop() {
		n, err := source.ReadFrames(out)
		if err == io.EOF {
			if _, err := seeker.SeekTime(0); err != nil {
				b.Fatal(err)
			}
			continue
		}
		if n != frames || err != nil {
			b.Fatalf("decoded %d frames with error %v", n, err)
		}
	}
}
