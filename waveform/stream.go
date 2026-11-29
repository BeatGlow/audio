package waveform

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

// StreamWaveForm retains the latest stereo PCM peaks. Its zero value uses the
// default live options. One consumer owns it and must serialize its methods.
// It must not be copied after first use.
type StreamWaveForm struct {
	peaks                 []audio.StereoSample
	next, count           int
	epoch, end            uint64
	sampleRate, pointRate uint64
	windowFrames          uint64
	phase                 uint64
	peak                  audio.StereoSample
}

// NewStreamWaveForm configures a live waveform for the supplied PCM rate.
func NewStreamWaveForm(options Options) (*StreamWaveForm, error) {
	sampleRate := options.SampleRate
	if sampleRate == 0 {
		sampleRate = DefaultLiveSampleRate
	}
	pointRate := options.LivePointsPerSecond
	if pointRate == 0 {
		pointRate = DefaultLivePointsPerSecond
	}
	points := options.LiveWindowPoints
	if points == 0 {
		points = DefaultLiveWindowPoints
	}
	if sampleRate < 1 || pointRate < 1 || pointRate > sampleRate || points < 1 || points > math.MaxInt/8 ||
		uint64(points) > (math.MaxUint64-uint64(sampleRate))/uint64(sampleRate) {
		return nil, fmt.Errorf(
			"%w: %d live points at %d points per second and %d Hz",
			ErrOptions,
			points,
			pointRate,
			sampleRate,
		)
	}
	wave := newStreamWaveForm(uint64(sampleRate), uint64(pointRate), points)
	return &wave, nil
}

func newStreamWaveForm(sampleRate, pointRate uint64, points int) StreamWaveForm {
	return StreamWaveForm{
		peaks:        make([]audio.StereoSample, points),
		sampleRate:   sampleRate,
		pointRate:    pointRate,
		windowFrames: 1 + (uint64(points)*sampleRate-1)/pointRate,
	}
}

// AddBatch accepts consecutive samples from a PCM stream. A new epoch clears
// the old waveform. Missing samples advance it through silence.
func (w *StreamWaveForm) AddBatch(batch audio.StreamBatch) {
	size := uint64(len(batch.Frames))
	end := batch.FirstFrame + size
	if size == 0 || end < batch.FirstFrame || batch.Epoch < w.epoch {
		return
	}
	if w.peaks == nil {
		*w = newStreamWaveForm(DefaultLiveSampleRate, DefaultLivePointsPerSecond, DefaultLiveWindowPoints)
	}
	if batch.Epoch != w.epoch || batch.FirstFrame > w.end && batch.FirstFrame-w.end >= w.windowFrames {
		w.next, w.count, w.phase = 0, 0, 0
		w.peak = audio.StereoSample{}
		w.epoch, w.end = batch.Epoch, batch.FirstFrame
	}
	if end <= w.end {
		return
	}
	frames := batch.Frames
	if batch.FirstFrame < w.end {
		frames = frames[w.end-batch.FirstFrame:]
	} else if w.end != 0 {
		w.advanceGap(batch.FirstFrame - w.end)
	}
	for _, frame := range frames {
		w.peak = waveformPeak(w.peak, waveformStereoMagnitude(frame))
		w.phase += w.pointRate
		if w.phase >= w.sampleRate {
			w.appendPeak(w.peak)
			w.peak = audio.StereoSample{}
			w.phase -= w.sampleRate
		}
	}
	w.end = end
}

// Carry the fractional frame remainder across bins, batches, and gaps so that
// rates such as 44.1 kHz at 40 points per second do not drift.
func (w *StreamWaveForm) advanceGap(frames uint64) {
	w.phase += frames * w.pointRate
	if complete := w.phase / w.sampleRate; complete > 0 {
		w.appendPeak(w.peak)
		for range complete - 1 {
			w.appendPeak(audio.StereoSample{})
		}
		w.peak = audio.StereoSample{}
	}
	w.phase %= w.sampleRate
}

func (w *StreamWaveForm) appendPeak(peak audio.StereoSample) {
	w.peaks[w.next] = peak
	w.next = (w.next + 1) % len(w.peaks)
	w.count = min(w.count+1, len(w.peaks))
}

// ReadLatest copies the newest complete stereo points into dst as left and
// right peak pairs. It returns the number of points written.
func (w *StreamWaveForm) ReadLatest(dst [][Channels]float32) int {
	count := min(len(dst), w.count)
	if count == 0 {
		return 0
	}
	first := (w.next - count + len(w.peaks)) % len(w.peaks)
	for i := range count {
		peak := w.peaks[(first+i)%len(w.peaks)]
		dst[i] = [Channels]float32{peak.Left, peak.Right}
	}
	return count
}
