package audio

const (
	// WaveformPCMFrames is the number of stereo frames in each 25 ms live point.
	WaveformPCMFrames = 48_000 / 40
	// WaveformWindowPoints is the capacity of the eight-second live waveform.
	WaveformWindowPoints = 8 * 40
)

// StreamWaveForm retains the most recent eight seconds of the 48 kHz stereo PCM
// peak envelope. The zero value is ready to use. One consumer owns it and must
// serialize calls to its methods.
type StreamWaveForm struct {
	peaks   [WaveformWindowPoints]StereoSample
	next    int
	count   int
	epoch   uint64
	end     uint64
	inPoint int
	peak    StereoSample
}

// AddBatch accepts consecutive samples from a PCM stream. A new stream epoch
// clears the old waveform. Missing samples advance it through silence.
func (w *StreamWaveForm) AddBatch(batch StreamBatch) {
	size := uint64(len(batch.Frames))
	end := batch.FirstFrame + size
	if size == 0 || end < batch.FirstFrame || batch.Epoch < w.epoch {
		return
	}
	largeGap := batch.FirstFrame > w.end && batch.FirstFrame-w.end >= WaveformWindowPoints*WaveformPCMFrames
	if batch.Epoch != w.epoch || largeGap {
		*w = StreamWaveForm{
			epoch: batch.Epoch,
			end:   batch.FirstFrame,
		}
	}
	if end <= w.end {
		return
	}
	frames := batch.Frames
	if batch.FirstFrame < w.end {
		frames = frames[w.end-batch.FirstFrame:]
	} else if w.end != 0 {
		skipped := w.inPoint + int(batch.FirstFrame-w.end)
		if complete := skipped / WaveformPCMFrames; complete > 0 {
			w.appendPeak(w.peak)
			for range complete - 1 {
				w.appendPeak(StereoSample{})
			}
			w.peak = StereoSample{}
		}
		w.inPoint = skipped % WaveformPCMFrames
	}
	for _, frame := range frames {
		w.peak = waveformPeak(w.peak, waveformStereoMagnitude(frame))
		w.inPoint++
		if w.inPoint == WaveformPCMFrames {
			w.appendPeak(w.peak)
			w.inPoint, w.peak = 0, StereoSample{}
		}
	}
	w.end = end
}

func (w *StreamWaveForm) appendPeak(peak StereoSample) {
	w.peaks[w.next] = peak
	w.next = (w.next + 1) % len(w.peaks)
	w.count = min(w.count+1, len(w.peaks))
}

// ReadLatest copies the newest complete stereo points into dst as left and
// right peak pairs. It returns the number of points written.
func (w *StreamWaveForm) ReadLatest(dst [][2]float32) int {
	count := min(len(dst), w.count)
	first := (w.next + len(w.peaks) - count) % len(w.peaks)
	for i := range count {
		peak := w.peaks[(first+i)%len(w.peaks)]
		dst[i] = [2]float32{peak.Left, peak.Right}
	}
	return count
}
