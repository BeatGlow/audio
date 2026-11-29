package s3m

import "github.com/BeatGlow/audio/internal/st3sinc"

// sbPro uses the 8-bit DMA mixer and stereo assignment from Scream Tracker 3.
// The hardware routine is adapted from st3play (see internal/st3sinc/LICENSE.st3play).
type sbPro struct {
	pcm         *hardwarePCM
	resampler   st3sinc.Resampler
	volumeTable [2048]int8
}

var sbVolume = [...]int{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 60,
	64, 68, 72, 76, 80, 85, 89, 93, 97, 101, 105, 109, 113, 117,
	121, 125, 129, 133, 137, 141, 145, 149, 153, 157, 161, 165,
	170, 174, 178, 182, 186, 190, 194, 198, 202, 206, 210, 214,
	218, 222, 226, 230, 234, 238, 242, 246, 250, 255, 255}

func newSBPro(pcm *hardwarePCM, rate int) sbPro {
	timeConstant := 233
	if pcm.stereo {
		timeConstant = 210
	}
	s := sbPro{
		pcm:       pcm,
		resampler: st3sinc.New(1000000/float64(256-timeConstant), rate),
	}
	width := 2048 * 16 / pcm.master
	low := (2048 - width) / 2
	delta := 65536 / width
	for i := range s.volumeTable {
		switch {
		case i < low:
			s.volumeTable[i] = -128
		case i < low+width:
			s.volumeTable[i] = int8((i-low)*delta>>8 ^ 0x80)
		default:
			s.volumeTable[i] = 127
		}
	}
	return s
}

func (s *sbPro) sample() st3sinc.Frame {
	return s.resampler.Sample(s.mix)
}

func (s *sbPro) mix() st3sinc.Frame {
	left, right := 1024, 1024
	for i := range s.pcm.channels {
		ch := &s.pcm.channels[i]
		position := ch.position
		if ch.step == 0 || ch.sample == nil || position >= uint32(ch.sample.end) {
			continue
		}
		value := int(ch.sample.data[position]) * sbVolume[ch.volume] >> 8
		switch {
		case !s.pcm.stereo || ch.stereo >= 4:
			left, right = left+value, right+value
		case (i >= 8) == (ch.stereo&1 == 0):
			left += value
		default:
			right += value
		}
		fraction := ch.fraction + ch.step
		next := position + fraction>>16
		if next >= uint32(ch.sample.end) {
			if ch.sample.start < 0 {
				ch.step = 0
			} else {
				next += uint32(int32(int16(ch.sample.start - ch.sample.end)))
			}
		}
		ch.position, ch.fraction = next, fraction&0xffff
	}
	return st3sinc.Frame{float32(s.volumeTable[left&2047]) / 128, float32(s.volumeTable[right&2047]) / 128}
}
