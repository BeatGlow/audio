package verify

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/BeatGlow/audio"
)

// PCM compares stereo float output with an interleaved S16LE capture.
type PCM struct {
	reference                   io.Reader
	remaining                   int
	scratch                     []byte
	frames                      int
	windowFrames, windowStart   int
	window, overall             measurements
	failedWindows, firstFailure int
	worstWindow                 PCMWindow
}

type measurements struct {
	squaredError, actualEnergy, referenceEnergy float64
	cross, peak                                 float64
	samples                                     int
}

// ComparePCM prepares a comparison against a capture of length frames.
// Blocks are measured in consecutive quarter-second windows.
func ComparePCM(reference io.Reader, frames, rate int) *PCM {
	return &PCM{
		reference:    reference,
		remaining:    frames,
		windowFrames: max(1, rate/4),
		firstFailure: -1,
	}
}

// Add consumes matching frames until the capture ends.
func (p *PCM) Add(pcm audio.Buffer[float32]) error {
	n := min(pcm.Frames(), p.remaining)
	if n == 0 {
		return nil
	}
	if cap(p.scratch) < n*4 {
		p.scratch = make([]byte, n*4)
	}
	raw := p.scratch[:n*4]
	if _, err := io.ReadFull(p.reference, raw); err != nil {
		return err
	}
	if pcm.Channels() != 2 {
		return errors.New("verification PCM is not stereo")
	}
	for i := range n {
		for ch := range 2 {
			expected := float64(int16(binary.LittleEndian.Uint16(raw[4*i+2*ch:]))) / 32768
			actual := float64(pcm[ch][i])
			p.window.add(actual, expected)
		}
		if p.window.samples == p.windowFrames*2 {
			p.finishWindow()
		}
	}
	p.frames += n
	p.remaining -= n
	return nil
}

// Statistics reports the number of compared frames, RMS error, peak error
// and normalized waveform correlation.
func (p *PCM) Statistics() (frames int, rms, peak, correlation float64) {
	p.finishWindow()
	return p.frames, p.overall.rms(), p.overall.peak, p.overall.correlation()
}

// Deviations reports windows outside the established sequencer PCM tolerances.
func (p *PCM) Deviations() (count, firstFrame int) {
	p.finishWindow()
	return p.failedWindows, p.firstFailure
}

func (p *PCM) finishWindow() {
	w := p.window
	if w.samples == 0 {
		return
	}
	// Same fixed bounds as the Phase 6A MOD comparisons.
	audible := math.Sqrt(w.referenceEnergy/float64(w.samples)) >= .01
	rms, correlation := w.rms(), w.correlation()
	if p.windowStart == 0 || rms > p.worstWindow.RMS {
		p.worstWindow = PCMWindow{Frame: p.windowStart, RMS: rms, Peak: w.peak, Correlation: correlation}
	}
	if rms > .025 || w.peak > .30 || audible && correlation < .94 {
		p.failedWindows++
		if p.firstFailure < 0 {
			p.firstFailure = p.windowStart
		}
	}
	p.windowStart += w.samples / 2
	p.overall.squaredError += w.squaredError
	p.overall.actualEnergy += w.actualEnergy
	p.overall.referenceEnergy += w.referenceEnergy
	p.overall.cross += w.cross
	p.overall.peak = max(p.overall.peak, w.peak)
	p.overall.samples += w.samples
	p.window = measurements{}
}

func (m *measurements) add(actual, expected float64) {
	delta := actual - expected
	m.squaredError += delta * delta
	m.actualEnergy += actual * actual
	m.referenceEnergy += expected * expected
	m.cross += actual * expected
	m.peak = max(m.peak, math.Abs(delta))
	m.samples++
}

func (m measurements) rms() float64 {
	if m.samples == 0 {
		return 0
	}
	return math.Sqrt(m.squaredError / float64(m.samples))
}

func (m measurements) correlation() float64 {
	if energy := m.actualEnergy * m.referenceEnergy; energy > 0 {
		return m.cross / math.Sqrt(energy)
	}
	if m.actualEnergy == m.referenceEnergy {
		return 1
	}
	return 0
}

// PCMWindow describes one quarter-second comparison window.
type PCMWindow struct {
	Frame                  int
	RMS, Peak, Correlation float64
}

type PCMComparison struct {
	Frames, Windows, Failed int
	FirstFailed             int
	RMS, Peak, Correlation  float64
	WorstRMSWindow          PCMWindow
}

// ComparePCMFile compares the complete supported prefix in quarter-second windows.
// delay is a fixed mixer alignment and is applied only to PCM.
func ComparePCMFile(dir string, id, rate, delay int, got []float32) (PCMComparison, error) {
	result := PCMComparison{FirstFailed: -1}
	if len(got) == 0 {
		return result, nil
	}
	name := filepath.Join(dir, fmt.Sprintf("%d-%d.raw", id, rate))
	raw, err := os.ReadFile(name)
	if err != nil {
		return result, err
	}
	return CompareSamples(raw, name, rate, delay, got)
}

func CompareSamples(raw []byte, name string, rate, delay int, got []float32) (PCMComparison, error) {
	result := PCMComparison{FirstFailed: -1}
	if len(raw)%4 != 0 {
		return result, fmt.Errorf("%s: reference does not contain whole stereo S16LE frames", name)
	}
	frames := len(got) / 2
	if delay < 0 || len(raw)/4-delay < frames {
		return result, fmt.Errorf("%s: reference too short for %d playable frames and %d alignment frames", name, frames, delay)
	}
	compare := ComparePCM(bytes.NewReader(raw[delay*4:]), frames, rate)
	var left, right [1024]float32
	for start := 0; start < frames; {
		count := min(len(left), frames-start)
		for offset := range count {
			left[offset] = got[2*(start+offset)]
			right[offset] = got[2*(start+offset)+1]
		}
		if err := compare.Add(audio.Buffer[float32]{left[:count], right[:count]}); err != nil {
			return result, err
		}
		start += count
	}
	result.Frames, result.RMS, result.Peak, result.Correlation = compare.Statistics()
	result.Windows = (frames + compare.windowFrames - 1) / compare.windowFrames
	result.Failed, result.FirstFailed = compare.Deviations()
	result.WorstRMSWindow = compare.worstWindow
	return result, nil
}

func PrintPCM(out io.Writer, pcm PCMComparison, rate int) error {
	if pcm.Frames == 0 {
		_, err := fmt.Fprintln(out, "    PCM: no playable frames before deferred command")
		return err
	}
	summary := "all windows within bounds"
	if pcm.Failed > 0 {
		summary = fmt.Sprintf("%d/%d windows exceed bounds, first at %.3f s", pcm.Failed, pcm.Windows, float64(pcm.FirstFailed)/float64(rate))
	}
	_, err := fmt.Fprintf(out, "    PCM: RMS error %.5f, peak error %.5f, correlation %.4f (%s)\n", pcm.RMS, pcm.Peak, pcm.Correlation, summary)
	return err
}
