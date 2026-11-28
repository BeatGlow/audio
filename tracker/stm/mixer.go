package stm

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/pcm"
	"github.com/BeatGlow/audio/synth"
)

type busInstrument[T audio.Sample] struct {
	voices *[channels]channel
	driver Driver
}

func (i busInstrument[T]) NewVoice(format audio.PCMFormat) (synth.Voice[T], error) {
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	if len(format.Layout) != 1 && len(format.Layout) != 2 {
		return nil, fmt.Errorf("%w: STM requires mono or stereo output", audio.ErrPCMFormat)
	}
	input := format.Clone()
	input.Encoding = audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 64}
	mixer := &monoMixer{format: input, voices: i.voices, driver: i.driver}
	output, err := pcm.ConvertSource[T](mixer, format.Encoding)
	if err != nil {
		return nil, err
	}
	return &monoVoice[T]{Source: output, mixer: mixer}, nil
}

type monoVoice[T audio.Sample] struct {
	audio.Source[T]
	mixer *monoMixer
}

func (v *monoVoice[T]) Active() bool { return v.mixer.active }

func (v *monoVoice[T]) Schedule(event synth.VoiceEvent) error {
	switch event.Control.(type) {
	case synth.Trigger:
		v.mixer.active = true
	case synth.Cut:
		v.mixer.active = false
	default:
		return errors.New("unsupported STM mixer control")
	}
	return nil
}

type monoMixer struct {
	format audio.PCMFormat
	voices *[channels]channel
	active bool
	driver Driver
}

func (m *monoMixer) PCMFormat() audio.PCMFormat { return m.format.Clone() }

func (m *monoMixer) ReadFrames(dst audio.Buffer[float64]) (int, error) {
	if dst.Channels() != len(m.format.Layout) {
		return 0, audio.ErrPCMFormat
	}
	for i := range dst.Samples() {
		value := 0.0
		if m.active {
			value = m.sample()
		}
		for _, plane := range dst {
			plane[i] = value
		}
	}
	return dst.Samples(), nil
}

func (m *monoMixer) sample() float64 {
	var sum int8
	for i := range m.voices {
		c := &m.voices[i]
		if m.driver != ST23 && c.position>>16 >= uint32(c.end) {
			if c.start == noLoop {
				continue
			}
			c.position = uint32(c.start)<<16 | c.position&0xffff
		}
		// The sample cursor advances before reading, including on a
		// fresh trigger and on the first frame after wrapping a loop.
		c.position += c.step
		if m.driver == ST23 && c.position>>16 >= uint32(c.end) {
			position := c.start
			if position == noLoop {
				c.position = uint32(c.end)<<16 | c.position&0xffff
				continue
			}
			c.position = uint32(position)<<16 | c.position&0xffff
		}
		position := c.position >> 16
		if c.mixVolume <= 64 && position < uint32(c.end) && position < uint32(len(c.pcm)) {
			sum += int8(int(c.mixVolume) * int(c.pcm[position]) >> 8)
		}
	}
	return float64(sum) / 128
}
