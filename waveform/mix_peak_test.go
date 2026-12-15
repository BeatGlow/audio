package waveform

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio"
)

// referenceWaveform adds one frame at a time, as File did before frames that
// share a bin were reduced together.
type referenceWaveform struct {
	peaks        []stereoSample
	frames       int64
	framesPerBin int64
}

func (w *referenceWaveform) add(peak stereoSample) {
	bin := int(w.frames / w.framesPerBin)
	if bin == len(w.peaks) {
		bin = len(w.peaks) / 2
		for i := range bin {
			w.peaks[i] = waveformPeak(w.peaks[2*i], w.peaks[2*i+1])
		}
		clear(w.peaks[bin:])
		w.framesPerBin *= 2
	}
	w.peaks[bin] = waveformPeak(w.peaks[bin], peak)
	w.frames++
}

func (w *referenceWaveform) addFrames(block audio.Buffer[float32], start, end int, mix []stereoSample) {
	for i := start; i < end; i++ {
		var sample stereoSample
		for channel, weights := range mix {
			addWeightedSample(&sample, block[channel][i], weights)
		}
		w.add(waveformStereoMagnitude(sample))
	}
}

// The bin-wise reduction must give the peaks of the frame-by-frame one bit
// for bit, for every layout and for blocks cut at any frame.
func TestAddMixedWaveformMatchesFrameByFrame(t *testing.T) {
	layouts := map[string]audio.Layout{
		"mono":     {audio.FrontCenter},
		"stereo":   {audio.FrontLeft, audio.FrontRight},
		"swapped":  {audio.FrontRight, audio.FrontLeft},
		"5.1":      {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight},
		"left+lfe": {audio.FrontLeft, audio.Subwoofer},
	}
	special := []float32{0, float32(math.Copysign(0, -1)), 1, -1, 1.5, -2, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()), 1e-30, -0.999}
	rng := rand.New(rand.NewPCG(1, 2))
	for name, layout := range layouts {
		mix := waveformMix(layout)
		for _, frames := range []int{1, 7, 4096, 4097, 100003} {
			block := make(audio.Buffer[float32], len(layout))
			for c := range block {
				block[c] = make([]float32, frames)
				for i := range block[c] {
					if rng.IntN(50) == 0 {
						block[c][i] = special[rng.IntN(len(special))]
					} else {
						block[c][i] = float32(rng.NormFloat64() * 0.4)
					}
				}
			}
			const points = 64
			want := referenceWaveform{peaks: make([]stereoSample, 2*points), framesPerBin: 1}
			got := fileWaveform{peaks: make([]stereoSample, 2*points), framesPerBin: 1}
			for start := 0; start < frames; {
				end := min(frames, start+1+rng.IntN(3000))
				want.addFrames(block, start, end, mix)
				addMixedWaveform(&got, block, start, end, mix)
				start = end
			}
			if got.frames != want.frames || got.framesPerBin != want.framesPerBin {
				t.Fatalf("%s, %d frames: %d frames at %d per bin, want %d at %d", name, frames, got.frames, got.framesPerBin, want.frames, want.framesPerBin)
			}
			for i := range got.peaks {
				g, w := got.peaks[i], want.peaks[i]
				if math.Float32bits(g.left) != math.Float32bits(w.left) || math.Float32bits(g.right) != math.Float32bits(w.right) {
					t.Fatalf("%s, %d frames: bin %d is %v, want %v", name, frames, i, g, w)
				}
			}
		}
	}
}
