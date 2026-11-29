package s3m

import (
	"github.com/BeatGlow/audio/internal/gf1"
	"github.com/BeatGlow/audio/internal/st3sinc"
)

// gusMixer follows the GF1 driver used by st3play. See the BSD license in
// internal/st3sinc/LICENSE.st3play.
type gusMixer struct {
	pcm         *hardwarePCM
	resampler   st3sinc.Resampler
	voices      []gusVoice
	next, steal int
}

type gusVoice struct {
	sample         *hardwareSample
	position       uint32 // 23.9 sample address
	step           uint32
	volume, target int
	pan            gf1.StereoPan
	used           int
	ramp, running  bool
}

var gusVolume = [...]int{
	4096, 36848, 40944, 43008, 45040, 46080, 47104, 48128, 49136, 49664, 50176,
	50688, 51200, 51712, 52224, 52736, 53232, 53504, 53760, 54016, 54272, 54528,
	54784, 55040, 55296, 55552, 55808, 56064, 56320, 56576, 56832, 57088, 57328,
	57472, 57600, 57728, 57856, 57984, 58112, 58240, 58368, 58496, 58624, 58752,
	58880, 59008, 59136, 59264, 59392, 59520, 59648, 59776, 59904, 60032, 60160,
	60288, 60416, 60544, 60672, 60800, 60928, 61056, 61184, 61312,
	256, // fade target for an old voice after allocation switches
}

func newGUS(pcm *hardwarePCM, rate int) *gusMixer {
	voices := pcm.gusVoices
	return &gusMixer{
		pcm:       pcm,
		voices:    make([]gusVoice, voices),
		resampler: st3sinc.New(gf1.VoiceClock/float64(voices), rate),
	}
}

func (v *gusVoice) slide(from, to int) {
	if from == to {
		return
	}
	v.volume = gusVolume[from] >> 1
	v.target = (gusVolume[to] >> 8) << 7
	v.ramp = true
}

func (g *gusMixer) update() {
	for i := range 48 {
		if i >= len(g.pcm.channels) {
			g.alloc()
			continue
		}
		ch := &g.pcm.channels[i]
		if ch.gusSlot >= 0 {
			voice := &g.voices[ch.gusSlot]
			if !ch.gusRestart {
				if ch.step != 0 {
					ch.position = 0
					if voice.sample == ch.sample {
						ch.position = voice.position >> gf1.AddressFractionBits
					}
				}
				step := ch.step >> 6
				switch len(g.voices) {
				case 24:
					step = ch.step * 2 / 85
				case 32:
					step = ch.step >> 5
				}
				voice.step = uint32(uint16(step) >> 1)
				voice.slide(ch.gusVolume, ch.volume)
				ch.gusVolume = ch.volume
				continue
			}
			voice.slide(ch.gusVolume, 64)
			voice.used = -4
			ch.gusVolume = 64
		}

		slot := g.alloc()
		ch.gusRestart = false
		if ch.sample == nil || ch.sample.end == 0 {
			ch.gusSlot = -1
			continue
		}
		ch.gusSlot = slot
		voice := &g.voices[slot]
		*voice = gusVoice{
			sample:   ch.sample,
			position: ch.position << gf1.AddressFractionBits,
			step:     uint32(uint16(ch.step>>6) >> 1),
			pan:      gf1.Pan(uint8(ch.pan)),
			used:     1,
			running:  true,
		}
		from := 1
		if ch.volume == from {
			from = 2
		}
		voice.slide(from, ch.volume)
		ch.gusVolume = ch.volume
	}
	for i := range g.voices {
		if v := &g.voices[i]; v.used < 0 {
			v.used++
		}
	}
}

func (g *gusMixer) alloc() int {
	for {
		for range g.voices {
			g.next = (g.next + 1) % len(g.voices)
			if g.voices[g.next].used == 0 {
				return g.next
			}
		}
		candidate, usage := -1, -103
		freed := false
		for i := range g.voices {
			v := &g.voices[i]
			if v.used > 0 {
				continue
			}
			if !v.running {
				v.used = 0
				freed = true
			}
			if v.used >= usage {
				candidate, usage = i, v.used
			}
		}
		if freed {
			continue
		}
		if candidate < 0 {
			g.steal = (g.steal + 1) % len(g.voices)
			candidate = g.steal
		}
		g.voices[candidate].used = 0
	}
}

func (g *gusMixer) sample() st3sinc.Frame { return g.resampler.Sample(g.mix) }

func (g *gusMixer) mix() st3sinc.Frame {
	left, right := 0, 0
	for i := range g.voices {
		v := &g.voices[i]
		if v.running {
			position := int(v.position >> gf1.AddressFractionBits)
			if position >= v.sample.end {
				if v.sample.start >= 0 {
					span := v.sample.end - v.sample.start
					position = v.sample.start + (position-v.sample.end)%span
					v.position = uint32(position)<<gf1.AddressFractionBits | v.position&gf1.AddressMask
				} else {
					v.running = false
				}
			}
			if v.running {
				a, b := int(v.sample.data[position])<<8, int(v.sample.data[position+1])<<8
				value := gf1.Interpolate(a, b, v.position)
				left += gf1.Attenuate(value, v.volume>>3, v.pan.Left)
				right += gf1.Attenuate(value, v.volume>>3, v.pan.Right)
				v.position += v.step
			}
		}
		if v.ramp {
			if v.volume < v.target {
				v.volume = min(v.volume+120, v.target)
			} else {
				v.volume = max(v.volume-120, v.target)
			}
			v.ramp = v.volume != v.target
		}
	}
	return st3sinc.Frame{
		gf1.Normalize(left),
		gf1.Normalize(right),
	}
}
