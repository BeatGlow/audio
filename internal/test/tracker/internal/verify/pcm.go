package verify

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

// Fixed corpus bounds make outliers visible at the same scale.
const (
	maxRMS         = .025
	maxPeak        = .30
	minCorrelation = .94
	quietRMS       = .01
)

type PCMComparison struct {
	Frames, Windows, Failed int
	FirstFailed             int
	RMS, Peak, Correlation  float64
}

type deviations struct {
	squaredError, peak, gotEnergy, wantEnergy, cross float64
	count                                            int
}

func (s *deviations) add(got, want float64) {
	delta := got - want
	s.squaredError += delta * delta
	s.peak = max(s.peak, math.Abs(delta))
	s.gotEnergy += got * got
	s.wantEnergy += want * want
	s.cross += got * want
	s.count++
}

func (s deviations) rms() float64 {
	return math.Sqrt(s.squaredError / float64(s.count))
}

func (s deviations) correlation() float64 {
	if s.wantEnergy == 0 && s.gotEnergy == 0 {
		return 1
	}
	if s.wantEnergy == 0 || s.gotEnergy == 0 {
		return 0
	}
	return s.cross / math.Sqrt(s.gotEnergy*s.wantEnergy)
}

func (s deviations) exceedsLimit() bool {
	audible := math.Sqrt(s.wantEnergy/float64(s.count)) >= quietRMS
	return s.rms() > maxRMS || s.peak > maxPeak || audible && s.correlation() < minCorrelation
}

// ComparePCM compares the complete supported prefix in quarter-second windows.
// delay is a fixed mixer alignment and is applied only to PCM.
func ComparePCM(dir string, id, rate, delay int, got []float32) (PCMComparison, error) {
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
	if len(raw)/4-delay < len(got)/2 {
		return result, fmt.Errorf("%s: reference too short for %d playable frames and %d alignment frames", name, len(got)/2, delay)
	}
	result.Frames = len(got) / 2
	var entire deviations
	for start := 0; start < result.Frames; start += rate / 4 {
		end := min(result.Frames, start+rate/4)
		var window deviations
		for frame := start; frame < end; frame++ {
			for channel := range 2 {
				index := 4*(frame+delay) + 2*channel
				want := float64(int16(binary.LittleEndian.Uint16(raw[index:]))) / 32768
				value := float64(got[2*frame+channel])
				window.add(value, want)
				entire.add(value, want)
			}
		}
		result.Windows++
		if window.exceedsLimit() {
			result.Failed++
			if result.FirstFailed < 0 {
				result.FirstFailed = start
			}
		}
	}
	result.RMS, result.Peak, result.Correlation = entire.rms(), entire.peak, entire.correlation()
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
