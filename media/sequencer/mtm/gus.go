package mtm

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/gf1"
	"github.com/BeatGlow/audio/internal/st3sinc"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const (
	gusVoiceCount                        = 32
	gusRate                              = float64(gf1.VoiceClock) / gusVoiceCount
	gusInstrument sequencer.InstrumentID = 1
	gusAttackStep                        = 63
)

// GF1 volume register values measured from the original editor with C00
// through C40. The 12-bit mixer level occupies the register's upper bits.
var gusVolumeRegister = [65]uint16{
	0, 36864, 40960, 43346, 45056, 46369, 47442, 48350,
	49152, 49845, 50465, 51026, 51538, 52009, 52446, 52852,
	53248, 53604, 53941, 54259, 54561, 54848, 55122, 55384,
	55634, 55874, 56105, 56327, 56542, 56748, 56948, 57141,
	57344, 57525, 57700, 57871, 58037, 58198, 58355, 58508,
	58657, 58802, 58944, 59083, 59218, 59350, 59480, 59606,
	59730, 59852, 59970, 60087, 60201, 60313, 60423, 60531,
	60638, 60742, 60844, 60945, 61044, 61141, 61237, 61331,
	61424,
}

type gusSample struct {
	data       []int16
	start, end uint32
	loop       bool
}

type gusChannel struct {
	sample        *gusSample
	address, step uint32
	volume        int
	attackEnd     int
	pan           gf1.StereoPan
}

type gusBus struct {
	bank     []gusSample
	channels []gusChannel
	started  bool
}

func newGUSBus(m *Module) *gusBus {
	bus := &gusBus{
		bank:     make([]gusSample, len(m.Samples)),
		channels: make([]gusChannel, m.Channels),
	}
	var previous []int16
	for i, sample := range m.Samples {
		frames := sample.PCM.Frames()
		if frames == 0 {
			continue
		}
		// The last interpolation can read the byte after this sample in
		// GF1 RAM. The editor uploads the nonempty slots consecutively.
		pcm16 := make([]int16, frames+1)
		for index, value := range sample.PCM[0] {
			// The editor uploads the complemented signed high byte.
			pcm16[index] = ^int16(value*32768) &^ 255
		}
		if len(previous) != 0 {
			previous[len(previous)-1] = pcm16[0]
		}
		previous = pcm16
		s := gusSample{
			data: pcm16,
			end:  uint32(frames),
		}
		if loop := sample.loop(); loop != nil {
			s.start, s.end, s.loop = uint32(loop.StartFrame), uint32(loop.EndFrame), true
		}
		bus.bank[i] = s
	}
	return bus
}

func (b *gusBus) reset() {
	clear(b.channels)
	b.started = false
}

func (b *gusBus) start(ctx *sequencer.TickContext) error {
	if b.started {
		return nil
	}
	_, err := ctx.StartVoice(0, gusInstrument, synth.Trigger{Gain: 1}, sequencer.CutPrior)
	if err == nil {
		b.started = true
	}
	return err
}

func (b *gusBus) trigger(ch sequencer.ChannelID, state *channelState, frame int64) {
	c := &b.channels[ch]
	s := &b.bank[state.sample-1]
	if frame >= int64(s.end) {
		if !s.loop {
			c.sample = nil
			return
		}
		frame = int64(s.start) + (frame-int64(s.end))%int64(s.end-s.start)
	}
	c.sample = s
	c.address = uint32(frame) << gf1.AddressFractionBits
	b.update(ch, state.native.rate, 0, state.pan)
	// The native ramp end register has eight bits, while volume has twelve.
	c.attackEnd = int(gusVolumeRegister[state.volume] >> 8 << 4)
}

func (b *gusBus) update(ch sequencer.ChannelID, rate uint32, gain int, pan uint8) {
	c := &b.channels[ch]
	c.step = renaissancePitchStep(rate)
	c.pan = gf1.Pan(pan)
	c.volume = int(gusVolumeRegister[min(gain, 64)] >> 4)
}

func (b *gusBus) sample() st3sinc.Frame {
	var left, right int
	for i := range b.channels {
		v := &b.channels[i]
		if v.sample == nil {
			continue
		}
		s := v.sample
		addr := v.address >> gf1.AddressFractionBits
		if addr >= s.end {
			if !s.loop {
				v.sample = nil
				continue
			}
			addr = s.start + (addr-s.end)%(s.end-s.start)
			v.address = addr<<gf1.AddressFractionBits | v.address&gf1.AddressMask
		}
		value := int(s.data[addr])
		if v.step < gf1.AddressUnit && v.address&gf1.AddressMask != 0 {
			value = gf1.Interpolate(value, int(s.data[addr+1]), v.address)
		}
		if v.volume != 0 {
			left += gf1.Attenuate(value, v.volume, v.pan.Left)
			right += gf1.Attenuate(value, v.volume, v.pan.Right)
		}
		if v.attackEnd != 0 {
			v.volume = min(v.volume+gusAttackStep, v.attackEnd)
			if v.volume == v.attackEnd {
				v.attackEnd = 0
			}
		}
		v.address += v.step
	}
	return st3sinc.Frame{gf1.Normalize(left), gf1.Normalize(right)}
}

type gusBusInstrument[T audio.Sample] struct {
	bus *gusBus
}

func (i gusBusInstrument[T]) NewVoice(format audio.Format) (synth.Voice[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	left := -1
	if len(format.Layout) == 2 {
		for index, speaker := range format.Layout {
			if speaker == audio.FrontLeft {
				left = index
			}
		}
	}
	if left < 0 && len(format.Layout) != 1 {
		return nil, fmt.Errorf("%w: MTM requires mono or front stereo", audio.ErrFormat)
	}
	input := format.Clone()
	input.Encoding = audio.Encoding{
		Kind: audio.FloatPCM,
		Bits: 64,
	}
	mixer := &gusMixer{
		format:    input,
		left:      left,
		bus:       i.bus,
		resampler: st3sinc.New(gusRate, format.RateHz),
	}
	output, err := audio.ConvertSource[T](mixer, format.Encoding)
	if err != nil {
		return nil, err
	}
	return &gusBusVoice[T]{
		Source: output,
		mixer:  mixer,
	}, nil
}

type gusBusVoice[T audio.Sample] struct {
	audio.Source[T]
	mixer *gusMixer
}

func (v *gusBusVoice[T]) Active() bool { return v.mixer.active }

func (v *gusBusVoice[T]) Schedule(event synth.VoiceEvent) error {
	switch event.Control.(type) {
	case synth.Trigger:
		v.mixer.active = true
	case synth.Cut:
		v.mixer.active = false
	default:
		return errors.New("unsupported MTM GF1 control")
	}
	return nil
}

type gusMixer struct {
	format    audio.Format
	bus       *gusBus
	resampler st3sinc.Resampler
	left      int
	active    bool
}

func (m *gusMixer) PCMFormat() audio.Format { return m.format.Clone() }

func (m *gusMixer) ReadFrames(dst audio.Buffer[float64]) (int, error) {
	if dst.Channels() != len(m.format.Layout) {
		return 0, audio.ErrFormat
	}
	for i := range dst.Frames() {
		var frame st3sinc.Frame
		if m.active {
			frame = m.resampler.Sample(m.bus.sample)
		}
		if m.left < 0 {
			dst[0][i] = float64(frame[0]+frame[1]) * 0.5
		} else {
			dst[m.left][i] = float64(frame[0])
			dst[1-m.left][i] = float64(frame[1])
		}
	}
	return dst.Frames(), nil
}
