package waveform

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

// StreamBatch describes a run of consecutive stereo PCM frames. Count
// dropped frames in the next FirstFrame. On restart, increase Epoch and
// start FirstFrame at zero.
type StreamBatch struct {
	PCM        audio.Buffer[float32] // Equal-length normalized left and right planes.
	Epoch      uint64                // Increases when the stream restarts.
	FirstFrame uint64                // Frame offset within the epoch.
}

// Stream retains the latest stereo PCM peaks. Its zero value uses the
// default live options. One consumer owns it and must serialize its methods.
// It must not be copied after first use.
type Stream struct {
	peaks             []stereoSample
	next, count       int
	epoch, end        uint64
	rateHz, pointRate uint64
	windowFrames      uint64
	phase             uint64
	peak              stereoSample
}

// NewStream configures a live waveform for the supplied PCM rate.
func NewStream(options StreamOptions) (*Stream, error) {
	rateHz := options.RateHz
	if rateHz == 0 {
		rateHz = DefaultLiveRateHz
	}
	pointRate := options.PointsPerSecond
	if pointRate == 0 {
		pointRate = DefaultLivePointsPerSecond
	}
	points := options.WindowPoints
	if points == 0 {
		points = DefaultLiveWindowPoints
	}
	if rateHz < 1 || pointRate < 1 || pointRate > rateHz || points < 1 || points > math.MaxInt/8 ||
		uint64(points) > (math.MaxUint64-uint64(rateHz))/uint64(rateHz) {
		return nil, fmt.Errorf(
			"%w: %d live points at %d points per second and %d Hz",
			ErrOptions,
			points,
			pointRate,
			rateHz,
		)
	}
	wave := newStream(uint64(rateHz), uint64(pointRate), points)
	return &wave, nil
}

func newStream(rateHz, pointRate uint64, points int) Stream {
	return Stream{
		peaks:        make([]stereoSample, points),
		rateHz:       rateHz,
		pointRate:    pointRate,
		windowFrames: 1 + (uint64(points)*rateHz-1)/pointRate,
	}
}

// AddBatch consumes consecutive stereo samples without retaining the PCM.
// It ignores batches without two equal-length planes. A new epoch clears
// the old waveform. Missing frames advance it through silence.
func (w *Stream) AddBatch(batch StreamBatch) {
	if len(batch.PCM) != Channels {
		return
	}
	left, right := batch.PCM[0], batch.PCM[1]
	size := len(left)
	end := batch.FirstFrame + uint64(size)
	if size == 0 || size != len(right) || end < batch.FirstFrame || batch.Epoch < w.epoch {
		return
	}
	if w.peaks == nil {
		*w = newStream(DefaultLiveRateHz, DefaultLivePointsPerSecond, DefaultLiveWindowPoints)
	}
	if batch.Epoch != w.epoch || batch.FirstFrame > w.end && batch.FirstFrame-w.end >= w.windowFrames {
		w.next, w.count, w.phase = 0, 0, 0
		w.peak = stereoSample{}
		w.epoch, w.end = batch.Epoch, batch.FirstFrame
	}
	if end <= w.end {
		return
	}
	start := 0
	if batch.FirstFrame < w.end {
		start = int(w.end - batch.FirstFrame)
	} else if w.end != 0 {
		w.advanceGap(batch.FirstFrame - w.end)
	}
	for i := start; i < size; i++ {
		frame := stereoSample{
			left:  left[i],
			right: right[i],
		}
		w.peak = waveformPeak(w.peak, waveformStereoMagnitude(frame))
		w.phase += w.pointRate
		if w.phase >= w.rateHz {
			w.appendPeak(w.peak)
			w.peak = stereoSample{}
			w.phase -= w.rateHz
		}
	}
	w.end = end
}

// Carry the fractional frame remainder across bins, batches, and gaps so that
// rates such as 44.1 kHz at 40 points per second do not drift.
func (w *Stream) advanceGap(frames uint64) {
	w.phase += frames * w.pointRate
	if complete := w.phase / w.rateHz; complete > 0 {
		w.appendPeak(w.peak)
		for range complete - 1 {
			w.appendPeak(stereoSample{})
		}
		w.peak = stereoSample{}
	}
	w.phase %= w.rateHz
}

func (w *Stream) appendPeak(peak stereoSample) {
	w.peaks[w.next] = peak
	w.next = (w.next + 1) % len(w.peaks)
	w.count = min(w.count+1, len(w.peaks))
}

// ReadLatest copies the newest complete stereo points into dst as left and
// right peak pairs. It returns the number of points written.
func (w *Stream) ReadLatest(dst [][Channels]float32) int {
	count := min(len(dst), w.count)
	if count == 0 {
		return 0
	}
	first := (w.next - count + len(w.peaks)) % len(w.peaks)
	for i := range count {
		peak := w.peaks[(first+i)%len(w.peaks)]
		dst[i] = [Channels]float32{peak.left, peak.right}
	}
	return count
}
