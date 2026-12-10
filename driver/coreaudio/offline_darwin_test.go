//go:build !ios

package coreaudio

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"
)

const stereoTag = 101<<16 | 2 // kAudioChannelLayoutTag_Stereo

// renderOffline renders every frame the queue accepted to interleaved stereo
// float32, without a device. frames must fit in the queue's buffers.
func renderOffline[T PlaybackSample](t *testing.T, src audio.Buffer[T], format audio.Format, outRate int) []float32 {
	t.Helper()
	frames := len(src[0])
	p, err := OpenPlayback[T](t.Context(), format, PlaybackOptions{BlockFrames: frames, QueueBuffers: 2})
	if err != nil {
		var status *StatusError
		if errors.As(err, &status) && status.Status == -66680 {
			t.Skipf("no default CoreAudio device: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })

	out := audioDescription{
		rate:             float64(outRate),
		format:           linearPCM,
		flags:            floatPacked,
		bytesPerPacket:   8,
		framesPerPacket:  1,
		bytesPerFrame:    8,
		channelsPerFrame: 2,
		bitsPerChannel:   32,
	}
	layout := make([]byte, layoutHeader)
	binary.NativeEndian.PutUint32(layout, stereoTag)
	if err := p.lock(); err != nil {
		t.Fatal(err)
	}
	status := p.api.setOfflineFormat(p.queue, &out, unsafe.Pointer(&layout[0]))
	var render *audioQueueBuffer
	if err := statusError("AudioQueueSetOfflineRenderFormat", status); err == nil {
		err = statusError("AudioQueueAllocateBuffer", p.api.allocate(p.queue, uint32(frames*8), &render))
		if err != nil {
			t.Fatal(err)
		}
	} else {
		t.Fatal(err)
	}
	p.unlock()

	if n, err := p.WriteFrames(src); err != nil || n != frames {
		t.Fatalf("write %d frames: %d, %v", frames, n, err)
	}
	stamp := audioTimeStamp{flags: 1} // kAudioTimeStampSampleTimeValid
	var got []float32
	deadline := time.Now().Add(5 * time.Second)
	for len(got) < frames*2 && time.Now().Before(deadline) {
		want := min(frames-len(got)/2, frames)
		stamp.sampleTime = float64(len(got) / 2)
		if err := statusError("AudioQueueOfflineRender", p.api.offlineRender(p.queue, &stamp, render, uint32(want))); err != nil {
			t.Fatal(err)
		}
		n := int(render.size) / 8
		if n == 0 {
			t.Fatal("offline render produced no frames")
		}
		got = append(got, unsafe.Slice((*float32)(render.data), n*2)...)
	}
	return got
}

func testBuffer[T PlaybackSample](frames, channels int, fill func(channel, frame int) T) audio.Buffer[T] {
	src := make(audio.Buffer[T], channels)
	for c := range src {
		src[c] = make([]T, frames)
		for f := range src[c] {
			src[c][f] = fill(c, f)
		}
	}
	return src
}

func TestOfflineRender_IntegerSamplesSoundLikeTheFloatSource(t *testing.T) {
	const frames, rate = 4096, 48000
	stereo := audio.Layout{audio.FrontLeft, audio.FrontRight}
	tone := func(channel, frame int) float64 {
		return 0.5 * math.Sin(2*math.Pi*float64(440*(channel+1))*float64(frame)/rate)
	}
	format := func(kind audio.Kind, bits int) audio.Format {
		return audio.Format{RateHz: rate, Layout: stereo, Encoding: audio.Encoding{Kind: kind, Bits: bits}}
	}
	ref := renderOffline(t, testBuffer(frames, 2, func(c, f int) float32 { return float32(tone(c, f)) }),
		format(audio.FloatPCM, 32), rate)
	cases := map[string][]float32{
		"int16": renderOffline(t, testBuffer(frames, 2, func(c, f int) int16 { return int16(math.Round(tone(c, f) * 32768)) }),
			format(audio.SignedPCM, 16), rate),
		"int24": renderOffline(t, testBuffer(frames, 2, func(c, f int) int32 { return int32(math.Round(tone(c, f) * (1 << 23))) }),
			format(audio.SignedPCM, 24), rate),
		"int32": renderOffline(t, testBuffer(frames, 2, func(c, f int) int32 { return int32(math.Round(tone(c, f) * (1 << 31))) }),
			format(audio.SignedPCM, 32), rate),
	}
	for name, got := range cases {
		if len(got) != len(ref) {
			t.Errorf("%s rendered %d samples, float rendered %d", name, len(got), len(ref))
			continue
		}
		var worst, peak float64
		for i := range ref {
			worst = max(worst, math.Abs(float64(got[i]-ref[i])))
			peak = max(peak, math.Abs(float64(got[i])))
		}
		t.Logf("%s: max difference from float %.2e, peak %.3f", name, worst, peak)
		if peak < 0.4 || worst > 1e-3 {
			t.Errorf("%s differs from float: max difference %.2e, peak %.3f", name, worst, peak)
		}
	}
}

// CoreAudio mixes a channel the device lacks into the stereo pair itself.
// Its coefficients are not normalized, so a full-scale 5.1 mix sums above 1
// and can clip. The driver therefore reports no channel positions for such
// layouts and the audio package converts instead. If this test fails, the
// driver's deviceHasAllChannels rule needs a second look.
func TestOfflineRender_SurroundDownmixIsUnnormalized(t *testing.T) {
	const frames, rate = 1024, 48000
	layout := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight}
	format := audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	t.Logf("rows are stereo outputs (L, R), columns are inputs %v; each input carries DC 0.5", layout)
	matrix := make([][]float64, 2)
	for i := range matrix {
		matrix[i] = make([]float64, len(layout))
	}
	for in := range layout {
		got := renderOffline(t, testBuffer(frames, len(layout), func(c, f int) float32 {
			if c == in {
				return 0.5
			}
			return 0
		}), format, rate)
		// Skip the first frames to avoid any converter ramp.
		var sum [2]float64
		count := 0
		for f := frames / 2; f < len(got)/2; f++ {
			sum[0] += float64(got[f*2])
			sum[1] += float64(got[f*2+1])
			count++
		}
		for out := range 2 {
			matrix[out][in] = sum[out] / float64(count) / 0.5
		}
	}
	// Columns: FL FR FC LFE BL BR.
	want := [2][]float64{
		{1, 0, math.Sqrt2 / 2, 0, math.Sqrt2 / 2, 0},
		{0, 1, math.Sqrt2 / 2, 0, 0, math.Sqrt2 / 2},
	}
	for out, name := range []string{"L", "R"} {
		t.Logf("%s: %.4f", name, matrix[out])
		var sum float64
		for in, coeff := range matrix[out] {
			sum += coeff
			if math.Abs(coeff-want[out][in]) > 0.01 {
				t.Errorf("%s from %v = %.4f, want %.4f", name, layout[in], coeff, want[out][in])
			}
		}
		if sum <= 1 {
			t.Errorf("%s coefficients sum to %.4f, want more than 1 (unnormalized)", name, sum)
		}
	}
}
