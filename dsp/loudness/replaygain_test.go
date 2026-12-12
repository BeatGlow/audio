package loudness_test

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/loudness"
	"github.com/BeatGlow/audio/tag"
)

// ReplayGain 2.0 specification, "Reference level": the reference is -18 LUFS
// and a gain tag holds the dB that bring a recording to it. "Player
// requirements, Clipping prevention": the peak tag bounds the gain.

type seekPCM[T audio.Sample] struct{ pcmSource[T] }

func (s *seekPCM[T]) SeekFrame(n int64) error { s.offset = int(n); return nil }

func rgMeta(trackDB, trackPeak string) tag.Metadata {
	var f []tag.SourceTag
	if trackDB != "" {
		f = append(f, tag.SourceTag{Key: tag.ReplayGainTrackGain, Values: []string{trackDB}})
	}
	if trackPeak != "" {
		f = append(f, tag.SourceTag{Key: tag.ReplayGainTrackPeak, Values: []string{trackPeak}})
	}
	return tag.NewMetadata(f, nil)
}

func monoSource[T audio.Sample](samples []T, seek bool) audio.Source[T] {
	format := floatFormat(48000, 32, audio.MonoLayout)
	if _, ok := any(samples).([]float64); ok {
		format = floatFormat(48000, 64, audio.MonoLayout)
	}
	base := pcmSource[T]{format: format, planes: audio.Buffer[T]{samples}, chunk: len(samples)}
	if seek {
		return &seekPCM[T]{base}
	}
	return &base
}

func readAll[T audio.Sample](t *testing.T, src audio.Source[T], frames int) []T {
	t.Helper()
	dst := audio.Buffer[T]{make([]T, frames)}
	n, _ := src.ReadFrames(dst)
	return dst[0][:n]
}

func maxAbs[T audio.Sample](s []T) float64 {
	var m float64
	for _, v := range s {
		m = max(m, math.Abs(float64(v)))
	}
	return m
}

func TestReplayGainReference(t *testing.T) {
	both := tag.ReplayGain{
		Track: tag.Gain{DB: -6.48, Peak: 0.988525, HasDB: true, HasPeak: true},
		Album: tag.Gain{DB: -7.03, Peak: 1, HasDB: true, HasPeak: true},
	}
	ref, ok := loudness.ReplayGainReference(both, loudness.TrackMode)
	if !ok || !ref.HasIntegrated || math.Abs(ref.IntegratedLUFS-(-18+6.48)) > 1e-12 ||
		math.Abs(ref.TruePeakDBTP-20*math.Log10(0.988525)) > 1e-12 {
		t.Errorf("track = %+v, %v", ref, ok)
	}
	ref, ok = loudness.ReplayGainReference(both, loudness.AlbumMode)
	if !ok || math.Abs(ref.IntegratedLUFS-(-18+7.03)) > 1e-12 || ref.TruePeakDBTP != 0 {
		t.Errorf("album = %+v, %v", ref, ok)
	}
	// A missing level falls back to the other one.
	onlyAlbum := tag.ReplayGain{Album: both.Album}
	if ref, ok := loudness.ReplayGainReference(onlyAlbum, loudness.TrackMode); !ok || math.Abs(ref.IntegratedLUFS-(-18+7.03)) > 1e-12 {
		t.Errorf("track fallback = %+v, %v", ref, ok)
	}
	// A peak alone is no gain, and a missing peak reads as 0 dBTP.
	if _, ok := loudness.ReplayGainReference(tag.ReplayGain{Track: tag.Gain{Peak: 0.5, HasPeak: true}}, loudness.TrackMode); ok {
		t.Error("peak without gain accepted")
	}
	if ref, ok := loudness.ReplayGainReference(tag.ReplayGain{Track: tag.Gain{DB: 3, HasDB: true}}, loudness.TrackMode); !ok || ref.TruePeakDBTP != 0 {
		t.Errorf("missing peak = %+v, %v", ref, ok)
	}
	if _, ok := loudness.ReplayGainReference(tag.ReplayGain{}, loudness.AlbumMode); ok {
		t.Error("empty ReplayGain accepted")
	}
	if got := loudness.ReplayGainTarget(3); got.LUFS != -15 || got.PeakCeilingDBTP != 0 {
		t.Errorf("target = %+v", got)
	}
}

type floats interface{ ~float32 | ~float64 }

func testTaggedPeakGuard[T floats](t *testing.T) {
	// +10 dB with peak 0.8 can only be raised by 1.938 dB, to full scale.
	peak := T(0.8)
	src := monoSource([]T{peak, -peak, 0.1, 0}, false)
	out, err := loudness.ReplayGain(context.Background(), src, rgMeta("+10.00 dB", "0.8"), loudness.TrackMode, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := readAll(t, out, 4)
	if m := maxAbs(got); m > 1 || m < 0.9999 {
		t.Errorf("peak after gain = %v, want just below or at 1.0", m)
	}
}

func TestReplayGainKeepsTaggedPeaks(t *testing.T) {
	t.Run("float32", testTaggedPeakGuard[float32])
	t.Run("float64", testTaggedPeakGuard[float64])
}

// The factor from 10^(dB/20) can round above the exact one. For many peaks
// and gains the largest sample never exceeds 1.0 after the gain.
func TestReplayGainRoundingNeverClips(t *testing.T) {
	for i := 1; i <= 400; i++ {
		p := float64(i) / 401
		for _, gain := range []float64{0.1, 1, 3.7, 12, 40} {
			meta := tag.NewMetadata([]tag.SourceTag{
				{Key: tag.ReplayGainTrackGain, Values: []string{formatDB(gain)}},
				{Key: tag.ReplayGainTrackPeak, Values: []string{formatPeak(p)}},
			}, nil)
			rg := meta.ReplayGain().Track
			s64 := rg.Peak
			s32 := float32(s64)
			if float64(s32) > s64 {
				s32 = math.Nextafter32(s32, 0)
			}
			out64, err := loudness.ReplayGain(context.Background(), monoSource([]float64{s64}, false), meta, loudness.TrackMode, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := readAll(t, out64, 1); len(got) == 1 && got[0] > 1 {
				t.Fatalf("float64 peak %v gain %v -> %v", s64, gain, got[0])
			}
			out32, err := loudness.ReplayGain(context.Background(), monoSource([]float32{s32}, false), meta, loudness.TrackMode, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := readAll(t, out32, 1); len(got) == 1 && got[0] > 1 {
				t.Fatalf("float32 peak %v gain %v -> %v", s32, gain, got[0])
			}
		}
	}
}

func formatDB(db float64) string  { return strconv.FormatFloat(db, 'f', 2, 64) + " dB" }
func formatPeak(p float64) string { return strconv.FormatFloat(p, 'f', 6, 64) }

func TestReplayGainPreampAndMissingPeak(t *testing.T) {
	const quiet = 0.1
	// Gain 0 dB, peak 0.1, preamp +6 dB: the gain is allowed by the peak.
	out, err := loudness.ReplayGain(context.Background(), monoSource([]float64{quiet, -quiet}, false), rgMeta("0 dB", "0.1"), loudness.TrackMode, 6)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := readAll(t, out, 2)[0], quiet*math.Pow(10, 6.0/20); math.Abs(got-want) > 1e-12 {
		t.Errorf("+6 dB preamp = %v, want %v", got, want)
	}
	// A negative preamp always applies.
	out, _ = loudness.ReplayGain(context.Background(), monoSource([]float64{quiet}, false), rgMeta("-6.48 dB", "0.1"), loudness.TrackMode, -3)
	if got, want := readAll(t, out, 1)[0], quiet*math.Pow(10, -9.48/20); math.Abs(got-want) > 1e-12 {
		t.Errorf("-6.48 dB and -3 dB preamp = %v, want %v", got, want)
	}
	// Without a peak, a positive gain would be unsafe: samples stay put.
	out, _ = loudness.ReplayGain(context.Background(), monoSource([]float64{quiet}, false), rgMeta("+6 dB", ""), loudness.TrackMode, 0)
	if got := readAll(t, out, 1)[0]; got != quiet {
		t.Errorf("positive gain without peak = %v, want unchanged %v", got, quiet)
	}
	// A negative gain applies without a peak.
	out, _ = loudness.ReplayGain(context.Background(), monoSource([]float64{quiet}, false), rgMeta("-6 dB", ""), loudness.TrackMode, 0)
	if got, want := readAll(t, out, 1)[0], quiet*math.Pow(10, -6.0/20); math.Abs(got-want) > 1e-12 {
		t.Errorf("-6 dB without peak = %v, want %v", got, want)
	}
}

func TestReplayGainMeasuredFallback(t *testing.T) {
	const frames = 48000 * 5
	tone := make([]float64, frames)
	for i, v := range sine(48000, frames, 997, 0.3, 0) {
		tone[i] = float64(v)
	}
	// A large preamp makes the peak the limit.
	out0, err := loudness.ReplayGain(context.Background(), monoSource(tone, true), tag.Metadata{}, loudness.TrackMode, 30)
	if err != nil {
		t.Fatal(err)
	}
	got := readAll(t, out0, frames)
	if len(got) != frames {
		t.Fatalf("read %d frames after measuring, want %d: the source must be rewound", len(got), frames)
	}
	if m := maxAbs(got); m > 1 || m < 0.99 {
		t.Errorf("float64 measured peak = %v", m)
	}
	// With no preamp the measured loudness is brought to -18 LUFS.
	out, err := loudness.ReplayGain(context.Background(), monoSource(tone, true), tag.Metadata{}, loudness.TrackMode, 0)
	if err != nil {
		t.Fatal(err)
	}
	after, err := loudness.Measure(context.Background(), &seekPCM[float64]{pcmSource[float64]{
		format: floatFormat(48000, 64, audio.MonoLayout),
		planes: audio.Buffer[float64]{readAll(t, out, frames)},
		chunk:  frames,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(after.IntegratedLUFS-(-18)) > 0.05 {
		t.Errorf("integrated loudness = %v, want -18 LUFS", after.IntegratedLUFS)
	}
	// float32 PCM as well.
	small := make([]float32, frames)
	for i := range small {
		small[i] = float32(tone[i])
	}
	out32, err := loudness.ReplayGain(context.Background(), monoSource(small, true), tag.Metadata{}, loudness.TrackMode, 30)
	if err != nil {
		t.Fatal(err)
	}
	if m := maxAbs(readAll(t, out32, frames)); m > 1 || m < 0.99 {
		t.Errorf("float32 measured peak = %v", m)
	}
}

func TestReplayGainUnseekableUntagged(t *testing.T) {
	const quiet = 0.1
	out, err := loudness.ReplayGain(context.Background(), monoSource([]float64{quiet}, false), tag.Metadata{}, loudness.TrackMode, 6)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, out, 1)[0]; got != quiet {
		t.Errorf("positive preamp on an unmeasured source = %v, want unchanged", got)
	}
	out, _ = loudness.ReplayGain(context.Background(), monoSource([]float64{quiet}, false), tag.Metadata{}, loudness.TrackMode, -6)
	if got, want := readAll(t, out, 1)[0], quiet*math.Pow(10, -6.0/20); math.Abs(got-want) > 1e-12 {
		t.Errorf("-6 dB preamp = %v, want %v", got, want)
	}
	if _, err := loudness.ReplayGain[float64](nil, nil, tag.Metadata{}, loudness.TrackMode, 0); err == nil { //nolint:staticcheck
		t.Error("nil context accepted")
	}
	if _, err := loudness.ReplayGain[float64](context.Background(), nil, tag.Metadata{}, loudness.TrackMode, 0); err == nil {
		t.Error("nil source accepted")
	}
}
