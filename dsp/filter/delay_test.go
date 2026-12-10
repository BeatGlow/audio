package filter_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/filter"
)

// sliceSource returns its last frames together with io.EOF.
type sliceSource[T audio.Sample] struct {
	format audio.Format
	planes audio.Buffer[T]
	offset int
}

func (s *sliceSource[T]) PCMFormat() audio.Format { return s.format }

func (s *sliceSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	n := min(dst.Frames(), s.planes.Frames()-s.offset)
	for ch, plane := range dst {
		copy(plane, s.planes[ch][s.offset:s.offset+n])
	}
	s.offset += n
	if s.offset == s.planes.Frames() {
		return n, io.EOF
	}
	return n, nil
}

type contextSliceSource struct{ *sliceSource[int16] }

func (s contextSliceSource) ReadFramesContext(_ context.Context, dst audio.Buffer[int16]) (int, error) {
	return s.ReadFrames(dst)
}

func stereo[T audio.Sample](kind audio.Kind, bits int, planes ...[]T) *sliceSource[T] {
	return &sliceSource[T]{
		format: audio.Format{
			RateHz:   1000,
			Layout:   audio.StereoLayout,
			Encoding: audio.Encoding{Kind: kind, Bits: bits},
		},
		planes: planes,
	}
}

// drain reads the whole source in blocks of the requested size.
func drain[T audio.Sample](t *testing.T, source audio.Source[T], block int) audio.Buffer[T] {
	t.Helper()
	got := make(audio.Buffer[T], 2)
	dst := audio.Buffer[T]{make([]T, block), make([]T, block)}
	for range 100 {
		n, err := source.ReadFrames(dst)
		for ch := range got {
			got[ch] = append(got[ch], dst[ch][:n]...)
		}
		if errors.Is(err, io.EOF) {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("source did not end")
	return nil
}

func assertDelay[T audio.Sample](t *testing.T, source *sliceSource[T], d time.Duration, want ...[]T) {
	t.Helper()
	for _, block := range []int{1, 2, 3, 8} {
		source.offset = 0
		delayed, err := filter.Delay[T](source, d)
		if err != nil {
			t.Fatal(err)
		}
		if got := delayed.PCMFormat(); !got.Equal(source.format) {
			t.Fatalf("format = %+v, want %+v", got, source.format)
		}
		got := drain(t, delayed, block)
		for ch := range want {
			if !slices.Equal(got[ch], want[ch]) {
				t.Errorf("block %d, channel %d = %v, want %v", block, ch, got[ch], want[ch])
			}
		}
	}
}

func TestDelayPrependsSilence(t *testing.T) {
	signed := stereo(audio.SignedPCM, 16, []int16{1, 2, 3}, []int16{4, 5, 6})
	// Delays round to the nearest frame.
	assertDelay(t, signed, 1600*time.Microsecond, []int16{0, 0, 1, 2, 3}, []int16{0, 0, 4, 5, 6})
	assertDelay(t, signed, 5400*time.Microsecond,
		[]int16{0, 0, 0, 0, 0, 1, 2, 3}, []int16{0, 0, 0, 0, 0, 4, 5, 6})
	assertDelay(t, stereo(audio.UnsignedPCM, 8, []uint8{1}, []uint8{2}), 2*time.Millisecond,
		[]uint8{128, 128, 1}, []uint8{128, 128, 2})
	assertDelay(t, stereo(audio.UnsignedPCM, 24, []uint32{1}, []uint32{2}), time.Millisecond,
		[]uint32{1 << 23, 1}, []uint32{1 << 23, 2})
	assertDelay(t, stereo(audio.FloatPCM, 32, []float32{1}, []float32{-1}), time.Millisecond,
		[]float32{0, 1}, []float32{0, -1})
}

func TestDelayArguments(t *testing.T) {
	source := stereo(audio.SignedPCM, 16, []int16{1}, []int16{2})
	for _, d := range []time.Duration{0, 499 * time.Microsecond} {
		if got, err := filter.Delay[int16](source, d); err != nil || got != audio.Source[int16](source) {
			t.Errorf("Delay(%v) = %v, %v, want the source", d, got, err)
		}
	}
	if _, err := filter.Delay[int16](nil, time.Second); err == nil {
		t.Error("nil source accepted")
	}
	if _, err := filter.Delay[int16](source, -time.Nanosecond); err == nil {
		t.Error("negative delay accepted")
	}
	invalid := stereo(audio.UnsignedPCM, 16, []int16{1}, []int16{2})
	if _, err := filter.Delay[int16](invalid, time.Second); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("invalid format error = %v", err)
	}
	delayed, err := filter.Delay[int16](source, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := delayed.ReadFrames(audio.Buffer[int16]{{7}}); n != 0 || !errors.Is(err, audio.ErrFormat) {
		t.Errorf("mono read = %d, %v", n, err)
	}
	if _, ok := delayed.(audio.ContextSource[int16]); ok {
		t.Error("plain source gained context reads")
	}
	if _, ok := delayed.(audio.FrameSeeker); ok {
		t.Error("plain source gained seeking")
	}
	if _, ok := delayed.(audio.DurationSource); ok {
		t.Error("plain source gained a duration")
	}
}

func TestDelayContext(t *testing.T) {
	source := contextSliceSource{stereo(audio.SignedPCM, 16, []int16{1}, []int16{2})}
	delayed, err := filter.Delay[int16](source, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	contextual, ok := delayed.(audio.ContextSource[int16])
	if !ok {
		t.Fatal("context reads were lost")
	}
	dst := audio.Buffer[int16]{{7, 7}, {7, 7}}
	var none context.Context
	if n, err := contextual.ReadFramesContext(none, dst); n != 0 || !errors.Is(err, audio.ErrNilContext) {
		t.Errorf("nil context read = %d, %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, err := contextual.ReadFramesContext(ctx, dst); n != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read = %d, %v", n, err)
	}
	ctx = context.Background()
	if n, err := contextual.ReadFramesContext(ctx, dst); n != 1 || err != nil || dst[0][0] != 0 {
		t.Errorf("silent read = %d, %v into %v", n, err, dst)
	}
	if n, err := contextual.ReadFramesContext(ctx, dst); n != 1 || !errors.Is(err, io.EOF) || dst[1][0] != 2 {
		t.Errorf("source read = %d, %v into %v", n, err, dst)
	}
}

func TestDelaySeekAndDuration(t *testing.T) {
	format := stereo[int16](audio.SignedPCM, 16).format
	source, err := audio.NewRawSource[int16](
		bytes.NewReader([]byte{1, 0, 4, 0, 2, 0, 5, 0}),
		format,
		binary.LittleEndian,
	)
	if err != nil {
		t.Fatal(err)
	}
	delayed, err := filter.Delay(source, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	timed, ok := delayed.(audio.DurationSource)
	if !ok {
		t.Fatal("duration was lost")
	}
	if got, known := timed.Duration(); !known || got != 4*time.Millisecond {
		t.Errorf("duration = %v, %t", got, known)
	}
	seeker, ok := delayed.(audio.FrameSeeker)
	if !ok {
		t.Fatal("seeking was lost")
	}
	want := []int16{0, 0, 1, 2}
	drain(t, delayed, 3)
	for _, frame := range []int64{1, 3, 0, 2, 4} {
		if err := seeker.SeekFrame(frame); err != nil {
			t.Fatal(err)
		}
		if got := drain(t, delayed, 3); !slices.Equal(got[0], want[frame:]) {
			t.Errorf("after seek to %d got %v, want %v", frame, got[0], want[frame:])
		}
	}
	for _, frame := range []int64{-1, 5} {
		if err := seeker.SeekFrame(frame); err == nil {
			t.Errorf("seek to %d succeeded", frame)
		}
	}
}
