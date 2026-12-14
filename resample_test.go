package audio_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp"
)

type resampleInput[T audio.Sample] struct {
	format   audio.Format
	data     audio.Buffer[T]
	step     int
	position int
	terminal error
}

func (s *resampleInput[T]) PCMFormat() audio.Format { return s.format }

func (s *resampleInput[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	n := min(dst.Frames(), s.data.Frames()-s.position, s.step)
	for ch := range dst {
		copy(dst[ch][:n], s.data[ch][s.position:s.position+n])
	}
	s.position += n
	if s.position == s.data.Frames() {
		return n, s.terminal
	}
	return n, nil
}

func readResampled[T audio.Sample](t *testing.T, source audio.Source[T], block int) (audio.Buffer[T], error) {
	t.Helper()
	planes := make(audio.Buffer[T], len(source.PCMFormat().Layout))
	output := make(audio.Buffer[T], len(planes))
	for ch := range planes {
		planes[ch] = make([]T, block)
	}
	for {
		n, err := source.ReadFrames(planes)
		for ch := range output {
			output[ch] = append(output[ch], planes[ch][:n]...)
		}
		if err != nil {
			return output, err
		}
		if n == 0 {
			t.Fatal("resampled source returned no frames or error")
		}
	}
}

func TestResampleSourceMaintainsExactClockAcrossReads(t *testing.T) {
	const frames = 1303
	data := audio.Buffer[float64]{make([]float64, frames)}
	for i := range data[0] {
		data[0][i] = math.Sin(float64(i) / 6)
	}
	terminal := errors.New("upstream read failed after the last frame")
	for _, tc := range []struct {
		input, output int
		wantFrames    int
	}{
		{
			44_100,
			48_000,
			1419,
		},
		{
			48_000,
			44_100,
			1198,
		},
		{
			8_000,
			192_001,
			31_273,
		},
		{
			48_000,
			47_999,
			1303,
		},
		{
			math.MaxInt,
			math.MaxInt - 2,
			1303,
		},
	} {
		t.Run(fmt.Sprintf("%d_to_%d", tc.input, tc.output), func(t *testing.T) {
			format := audio.Format{
				RateHz: tc.input,
				Layout: audio.Layout{audio.Mono},
				Encoding: audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 64,
				},
			}
			resample := func(inBlock, outBlock int) []float64 {
				source := &resampleInput[float64]{
					format:   format,
					data:     data,
					step:     inBlock,
					terminal: terminal,
				}
				adapted, err := audio.ResampleSource(source, tc.output)
				if err != nil {
					t.Fatal(err)
				}
				wantFormat := format.Clone()
				wantFormat.RateHz = tc.output
				if got := adapted.PCMFormat(); !got.Equal(wantFormat) {
					t.Fatalf("output format = %+v, want %+v", got, wantFormat)
				}
				got, err := readResampled(t, adapted, outBlock)
				if len(got[0]) != tc.wantFrames || !errors.Is(err, terminal) {
					t.Fatalf(
						"decoded %d frames with %v, want %d frames with %v",
						len(got[0]),
						err,
						tc.wantFrames,
						terminal,
					)
				}
				return got[0]
			}
			if a, b := resample(256, 400), resample(7, 13); !slices.Equal(a, b) {
				t.Fatal("changing client or upstream read size changed resampled PCM")
			}
		})
	}
}

func TestResampleSourceStereoFloat32MatchesPlanarResampler(t *testing.T) {
	const inputHz, outputHz = 48_000, 44_100
	src := make([]dsp.Stereo, 1025)
	data := audio.Buffer[float32]{make([]float32, len(src)), make([]float32, len(src))}
	for i := range src {
		src[i] = dsp.Stereo{float32(math.Sin(float64(i) / 8)), float32(math.Cos(float64(i) / 11))}
		data[0][i], data[1][i] = src[i][0], src[i][1]
	}
	format := audio.Format{
		RateHz: inputHz,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	source := &resampleInput[float32]{
		format:   format,
		data:     data,
		step:     119,
		terminal: io.EOF,
	}
	adapted, err := audio.ResampleSource(source, outputHz)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readResampled(t, adapted, 41)
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	// The adapter widens float32 to float64, filters and narrows again.
	reference, err := dsp.NewKaiserPlanarResampler(inputHz, outputHz, 20_000, 2, 145)
	if err != nil {
		t.Fatal(err)
	}
	in := [][]float64{make([]float64, len(src)), make([]float64, len(src))}
	for i := range src {
		in[0][i], in[1][i] = float64(src[i][0]), float64(src[i][1])
	}
	out := [][]float64{make([]float64, len(src)), make([]float64, len(src))}
	count, _, err := reference.Process(out, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Frames() != count {
		t.Fatalf("decoded %d frames, want %d", got.Frames(), count)
	}
	for i := range count {
		if got[0][i] != float32(out[0][i]) || got[1][i] != float32(out[1][i]) {
			t.Fatalf("output frame %d differs from the planar resampler: %v %v", i, got[0][i], got[1][i])
		}
	}
}

func TestResampleSourceRejectsAliasesWithoutMixingChannels(t *testing.T) {
	const inputHz, outputHz, frames = 48_000, 16_000, 6144
	const lowHz, highHz = 2000, 12_000
	format := audio.Format{RateHz: inputHz,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
			audio.FrontCenter,
			audio.Subwoofer,
			audio.SideLeft,
			audio.SideRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		}}
	data := make(audio.Buffer[float64], len(format.Layout))
	for ch := range data {
		data[ch] = make([]float64, frames)
	}
	for i := range frames {
		data[0][i] = math.Sin(2 * math.Pi * lowHz * float64(i) / inputHz)
		data[1][i] = math.Sin(2 * math.Pi * highHz * float64(i) / inputHz)
		data[4][i] = 0.25
	}
	source := &resampleInput[float64]{
		format:   format,
		data:     data,
		step:     143,
		terminal: io.EOF,
	}
	adapted, err := audio.ResampleSource(source, outputHz)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readResampled(t, adapted, 211)
	if !errors.Is(err, io.EOF) || got.Frames() != frames/3 {
		t.Fatalf("decoded %d frames with %v", got.Frames(), err)
	}
	for _, tc := range []struct {
		channel int
		rms     float64
		epsilon float64
	}{
		{
			0,
			math.Sqrt(0.5),
			0.001,
		},
		{
			1,
			0,
			0.0001,
		},
		{
			2,
			0,
			0,
		},
		{
			3,
			0,
			0,
		},
		{
			4,
			0.25,
			// The filter keeps float32 coefficients, so DC gain is 1 to
			// within about 1e-8, which is -160 dB.
			1e-8,
		},
		{
			5,
			0,
			0,
		},
	} {
		signal := got[tc.channel][512:]
		var squares float64
		for _, sample := range signal {
			squares += sample * sample
		}
		rms := math.Sqrt(squares / float64(len(signal)))
		if math.Abs(rms-tc.rms) > tc.epsilon {
			t.Errorf("channel %s RMS = %g, want %g ± %g", format.Layout[tc.channel], rms, tc.rms, tc.epsilon)
		}
	}
}

func TestResampleSourceKeepsRightJustifiedUnsignedPCM(t *testing.T) {
	const frames, midpoint = 512, 1 << 23
	format := audio.Format{
		RateHz: 32_000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 24,
		},
	}
	data := audio.Buffer[uint32]{make([]uint32, frames), make([]uint32, frames)}
	for i := range frames {
		data[0][i] = midpoint
		data[1][i] = 2*midpoint - 1
	}
	source := &resampleInput[uint32]{
		format:   format,
		data:     data,
		step:     frames,
		terminal: io.EOF,
	}
	adapted, err := audio.ResampleSource(source, 48_000)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readResampled(t, adapted, 67)
	if !errors.Is(err, io.EOF) || got.Frames() != frames*3/2 {
		t.Fatalf("decoded %d frames with %v", got.Frames(), err)
	}
	for i, v := range got[0] {
		if v != midpoint {
			t.Errorf("unsigned silence changed at frame %d: %d", i, v)
			break
		}
	}
	for i, v := range got[1] {
		// The filter spans about 310 output frames, so the level
		// is steady well before the three quarter mark.
		if v >= 2*midpoint || i >= frames*3/4 && v != 2*midpoint-1 {
			t.Errorf("24-bit maximum changed at frame %d: %d", i, v)
			break
		}
	}
}

type durationResampleInput struct{ *resampleInput[float32] }

func (s *durationResampleInput) Duration() (time.Duration, bool) { return time.Second, true }

func (s *durationResampleInput) SeekTime(at time.Duration) (time.Duration, error) {
	return at, nil
}

func TestResampleSourceKeepsMediaDurationAndRejectsEmptyProgress(t *testing.T) {
	format := audio.Format{
		RateHz: 48_000,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	source := &durationResampleInput{&resampleInput[float32]{
		format: format,
		data:   audio.Buffer[float32]{{}},
	}}
	original, err := audio.ResampleSource(source, format.RateHz)
	if err != nil || original != source {
		t.Fatalf("matching rate should preserve source identity and capabilities: %v", err)
	}
	adapted, err := audio.ResampleSource(source, 44_100)
	if err != nil {
		t.Fatal(err)
	}
	known, ok := adapted.(audio.DurationSource)
	if !ok {
		t.Fatal("resampling lost source duration")
	}
	if got, known := known.Duration(); got != time.Second || !known {
		t.Fatalf("resampled duration = %v, %v", got, known)
	}
	if _, ok := adapted.(audio.FrameSeeker); ok {
		t.Fatal("causal resampling advertised seeking without a continuous history")
	}
	if n, err := adapted.ReadFrames(audio.Buffer[float32]{{}}); n != 0 || err != nil {
		t.Fatalf("zero-sized read consumed source: %d, %v", n, err)
	}
	if n, err := adapted.ReadFrames(audio.Buffer[float32]{{0}}); n != 0 || !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("non-progressing source produced %d frames with %v", n, err)
	}
}

type cyclingResampleInput struct{ format audio.Format }

func (s cyclingResampleInput) PCMFormat() audio.Format { return s.format }

func (s cyclingResampleInput) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	frames := dst.Frames()
	for _, plane := range dst {
		for i := range plane[:frames] {
			plane[i] = float32(i%23) / 23
		}
	}
	return frames, nil
}

func BenchmarkResampleSource(b *testing.B) {
	for _, tc := range []struct {
		name   string
		rate   int
		frames int
	}{
		{
			"stereo_48000_to_44100_235_frames",
			44_100,
			235,
		},
		{
			"stereo_48000_to_44100_1881_frames",
			44_100,
			1881,
		},
		{
			"stereo_48000_to_47999_256_frames",
			47_999,
			256,
		},
		{
			"stereo_48000_to_96000_512_frames",
			96_000,
			512,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			input := cyclingResampleInput{audio.Format{
				RateHz: 48_000,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 32,
				},
			}}
			source, err := audio.ResampleSource(input, tc.rate)
			if err != nil {
				b.Fatal(err)
			}
			dst := audio.Buffer[float32]{make([]float32, tc.frames), make([]float32, tc.frames)}
			b.ReportAllocs()
			b.SetBytes(int64(dst.Frames()) * 8)
			for b.Loop() {
				n, err := source.ReadFrames(dst)
				if n != tc.frames || err != nil {
					b.Fatalf("decoded %d frames with %v", n, err)
				}
			}
		})
	}
}

type resumedResampleInput struct {
	format audio.Format
	failed error
	reads  int
}

func (s *resumedResampleInput) PCMFormat() audio.Format { return s.format }
func (s *resumedResampleInput) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	s.reads++
	switch s.reads {
	case 1:
		return 0, nil
	case 2:
		dst[0][0] = 1
		return 1, s.failed
	default:
		dst[0][0] = 2
		return 1, io.EOF
	}
}

func TestResampleSourceResumesAfterTransientReadErrors(t *testing.T) {
	retry := errors.New("try reading again")
	upstream := &resumedResampleInput{
		format: audio.Format{
			RateHz: 8_000,
			Layout: audio.Layout{audio.Mono},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
		failed: retry,
	}
	source, err := audio.ResampleSource(upstream, 16_000)
	if err != nil {
		t.Fatal(err)
	}
	dst := audio.Buffer[float32]{{0, 0, 0}}
	for _, step := range []struct {
		frames int
		err    error
	}{
		{
			0,
			io.ErrNoProgress,
		},
		{
			2,
			retry,
		},
		{
			2,
			io.EOF,
		},
		{
			0,
			io.EOF,
		},
	} {
		if n, err := source.ReadFrames(dst); n != step.frames || !errors.Is(err, step.err) {
			t.Fatalf("read produced %d frames with %v, want %d with %v", n, err, step.frames, step.err)
		}
	}
}

type canceledResampleInput struct {
	*resampleInput[float32]
	cancel context.CancelFunc
	result error
}

func (s *canceledResampleInput) ReadFramesContext(ctx context.Context, dst audio.Buffer[float32]) (int, error) {
	n, err := s.ReadFrames(dst)
	if s.cancel == nil {
		return n, err
	}
	s.cancel()
	s.cancel = nil
	if s.result != nil {
		return n, s.result
	}
	return n, ctx.Err()
}

func TestResampleSourceReadsWithFreshContextAfterPartialCancellation(t *testing.T) {
	input := resampleInput[float32]{
		format: audio.Format{
			RateHz: 8_000,
			Layout: audio.Layout{audio.Mono},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
		data:     audio.Buffer[float32]{make([]float32, 64)},
		step:     1,
		terminal: io.EOF,
	}
	for i := range input.data[0] {
		input.data[0][i] = float32(math.Sin(float64(i) / 6))
	}
	reference := input
	baseline, err := audio.ResampleSource(&reference, 16_000)
	if err != nil {
		t.Fatal(err)
	}
	want, err := readResampled(t, baseline, 9)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("reference read ended with %v, want EOF", err)
	}

	cause := errors.New("screen hidden")
	joinedCause := errors.Join(cause, errors.New("capture paused"))
	for _, test := range []struct {
		name          string
		cause, result error
	}{
		{
			"source returns context error",
			nil,
			nil,
		},
		{
			"source returns EOF during cancellation",
			nil,
			io.EOF,
		},
		{
			"source returns the custom cause",
			cause,
			cause,
		},
		{
			"source wraps a joined context cause",
			joinedCause,
			fmt.Errorf("paused: %w", joinedCause),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			first, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			upstream := input
			stopRead := func() { cancel(test.cause) }
			adapted, err := audio.ResampleSource(&canceledResampleInput{
				&upstream,
				stopRead,
				test.result,
			}, 16_000)
			if err != nil {
				t.Fatal(err)
			}
			source, ok := adapted.(audio.ContextSource[float32])
			if !ok {
				t.Fatal("resampler did not preserve context-aware reads")
			}
			dst := audio.Buffer[float32]{make([]float32, 9)}
			n, err := source.ReadFramesContext(first, dst)
			if n <= 0 || n >= dst.Frames() || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled read returned (%d, %v), want partial PCM and context.Canceled", n, err)
			}
			got := slices.Clone(dst[0][:n])
			fresh, stop := context.WithCancel(t.Context())
			defer stop()
			for {
				n, err := source.ReadFramesContext(fresh, dst)
				got = append(got, dst[0][:n]...)
				if errors.Is(err, io.EOF) {
					break
				}
				if n == 0 || err != nil {
					t.Fatalf("read with a fresh context returned (%d, %v)", n, err)
				}
			}
			if !slices.Equal(got, want[0]) {
				t.Fatalf(
					"resuming produced %d frames, want the same %d PCM frames as an uninterrupted read",
					len(got),
					len(want[0]),
				)
			}
		})
	}
}

func TestResampleSourceReportsTransportFailureAfterCanceledPartialRead(t *testing.T) {
	transport := errors.New("capture disconnected")
	input := resampleInput[float32]{
		format: audio.Format{
			RateHz: 8_000,
			Layout: audio.Layout{audio.Mono},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
		data:     audio.Buffer[float32]{{1, 2}},
		step:     1,
		terminal: io.EOF,
	}
	cause := errors.New("screen hidden")
	for _, test := range []struct {
		name          string
		blockSize     int
		cause, result error
	}{
		{
			"standalone error with buffered output",
			1,
			nil,
			transport,
		},
		{
			"standalone error after output drains",
			4,
			nil,
			transport,
		},
		{
			"joined cancellation and transport",
			1,
			nil,
			errors.Join(context.Canceled, transport),
		},
		{
			"wrapped join with custom cause and EOF",
			4,
			cause,
			fmt.Errorf("capture: %w", errors.Join(cause, io.EOF, transport)),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			blockSize := test.blockSize
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			upstream := input
			stopRead := func() { cancel(test.cause) }
			adapted, err := audio.ResampleSource(&canceledResampleInput{
				&upstream,
				stopRead,
				test.result,
			}, 16_000)
			if err != nil {
				t.Fatal(err)
			}
			source, ok := adapted.(audio.ContextSource[float32])
			if !ok {
				t.Fatal("resampler did not preserve context-aware reads")
			}

			first := audio.Buffer[float32]{make([]float32, blockSize)}
			n, err := source.ReadFramesContext(ctx, first)
			if n != min(blockSize, 2) || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled read returned (%d, %v), want partial PCM and context.Canceled", n, err)
			}
			fresh, stop := context.WithCancel(t.Context())
			defer stop()
			dst := audio.Buffer[float32]{make([]float32, 4)}
			if remaining, err := source.ReadFramesContext(fresh, dst); remaining != 2-n || !errors.Is(err, transport) ||
				errors.Is(err, context.Canceled) || errors.Is(err, cause) || errors.Is(err, io.EOF) {
				t.Fatalf(
					"resumed read returned (%d, %v), want %d buffered frames and transport failure",
					remaining,
					err,
					2-n,
				)
			}
			if frames, err := source.ReadFramesContext(fresh, dst); frames != 2 || !errors.Is(err, io.EOF) {
				t.Fatalf("read after the transport failure returned (%d, %v), want 2 frames and EOF", frames, err)
			}
		})
	}
}
