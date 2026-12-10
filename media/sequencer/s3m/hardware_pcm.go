package s3m

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/st3sinc"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const (
	hardwareChannelID    = sequencer.ChannelID(channels + 1)
	hardwareInstrumentID = sequencer.InstrumentID(257)
)

// hardwareSample models ST3's signed 8-bit sample and its loop continuation.
type hardwareSample struct {
	data       []int8
	start, end int
}

func makeHardwareSample(sample Sample, signed bool) hardwareSample {
	if sample.PCM.Frames() == 0 {
		return hardwareSample{}
	}
	length := min(sample.PCM.Frames(), 64000)
	data := make([]int8, length+513)
	for i := range length {
		if sample.Flags&4 == 0 {
			data[i] = int8(math.Round(sample.PCM[0][i] * 128))
			continue
		}
		// Native ST3 reads 16-bit extensions as bytes, using the declared
		// length unchanged. Reconstruct those bytes from the decoded plane.
		word := uint16(int16(math.Round(sample.PCM[0][i/2] * 32768)))
		if !signed {
			word ^= 0x0080
		}
		data[i] = int8(word >> (8 * (i & 1)))
	}
	start, end := min(int(sample.LoopStart), length), min(int(sample.LoopEnd), length)
	if sample.Flags&1 != 0 && start >= 0 && start < end {
		span := end - start
		for i := end; i <= end+512; i++ {
			data[i] = data[start+(i-end)%span]
		}
		if end < 500 {
			end += (500-end+span-1)/span*span - span
		}
		return hardwareSample{
			data:  data,
			start: start,
			end:   end,
		}
	}
	value := int(data[length-1])
	for i := length; i < length+32; i++ {
		data[i] = int8(value)
		if value < 0 {
			value = min(value+4, 0)
		} else {
			value = max(value-4, 0)
		}
	}
	return hardwareSample{
		data:  data,
		start: -1,
		end:   length + 32,
	}
}

type hardwareChannel struct {
	sample             *hardwareSample
	position, fraction uint32
	step               uint32 // 16.16 sample step
	volume, stereo     int
	pan                int
	gusSlot, gusVolume int
	gusRestart         bool
}

type hardwarePCM struct {
	bank      []hardwareSample
	channels  [16]hardwareChannel
	stereo    bool
	master    int
	adlib     bool
	started   bool
	card      Clock
	gusVoices int
	gus       *gusMixer
	pan       [16]int
}

func (p *hardwarePCM) reset() {
	clear(p.channels[:])
	for i := range p.channels {
		p.channels[i].gusSlot = -1
		p.channels[i].pan = p.pan[i]
	}
	p.gus = nil
	p.adlib, p.started = false, false
}

func (p *hardwarePCM) nominalRate() uint32 {
	if p.card == GravisClock {
		return 38587
	}
	if p.stereo {
		return 22000
	}
	return 43478
}

func (r *Replay[T]) hardwareVoice(index int) *hardwareChannel {
	return &r.hardware.channels[r.module.ChannelSettings[index]]
}

func (r *Replay[T]) setHardwareVolume(index int) {
	state := &r.channels[index]
	r.hardwareVoice(index).volume = (min(state.volume, 64) * int(r.global)) >> 6
}

func (r *Replay[T]) setHardwarePeriod(index int, period float64) {
	channel := r.hardwareVoice(index)
	channel.step = 0
	if period > 0 {
		channel.step = hardwareStep(uint32(r.sourceRate(period)), r.hardware.nominalRate())
	}
}

func hardwareStep(hz, nominal uint32) uint32 {
	if hz < 65536 {
		return (hz << 16) / nominal
	}
	// The native port's slow division promotes the 16-bit remainder to
	// signed 32-bit before shifting. Preserve the wrapped high-note result.
	whole := int32((hz / nominal) << 16)
	fraction := int32((hz%nominal)<<16) / int32(nominal)
	return uint32(whole | fraction)
}

func (r *Replay[T]) playHardwareCell(index int, cell Cell) {
	state, channel := &r.channels[index], r.hardwareVoice(index)
	if cell.HasNote && cell.Instrument != 0 {
		state.startOffset = 0
		if cell.Instrument < 99 {
			state.selected = cell.Instrument
			if int(cell.Instrument) <= len(r.module.Samples) {
				sample := r.module.Samples[cell.Instrument-1]
				switch sample.Type {
				case 0:
				case 1:
					state.activeRate = min(sample.C2Speed, 65535)
					state.volume = min(int(sample.Volume), 63)
					state.baseVolume = state.volume
					channel.sample = &r.hardware.bank[state.selected-1]
					r.setHardwareVolume(index)
				default:
					state.selected = 0
				}
			}
		}
	}
	if state.selected == 0 {
		return
	}
	if cell.Command == 15 {
		state.startOffset = int(state.offset) * 256
	}
	if cell.HasNote && cell.Note == 254 {
		state.period, state.target = 0, 65535
		state.volume = 0
		channel.position, channel.fraction, channel.step, channel.sample = 1, 0, 0, nil
		channel.gusRestart = true
		r.setHardwareVolume(index)
	} else if cell.HasNote && cell.Note < 254 {
		state.note = cell.Note
		state.target = r.samplePeriod(cell.Note, state.activeRate)
		if !tonePortamento(cell.Command) {
			channel.position, channel.fraction = uint32(state.startOffset), 0
			channel.gusRestart = true
		}
		if state.period == 0 || !tonePortamento(cell.Command) {
			state.period = state.target
			state.phase, state.modulated = 0, false
			r.setHardwarePeriod(index, state.period)
		}
	}
	if cell.HasVolume {
		state.volume = min(int(cell.Volume), 63)
		state.baseVolume = state.volume
		r.setHardwareVolume(index)
	}
	if state.modulated && (cell.Command == 0 || cell.Command == 4) {
		state.modulated = false
		r.setHardwarePeriod(index, state.period)
	}
}

func newHardwarePCM(m *Module, card Clock) *hardwarePCM {
	p := &hardwarePCM{
		bank:      make([]hardwareSample, len(m.Samples)),
		card:      card,
		gusVoices: 16,
	}
	master := m.MasterVolume
	if m.SampleFormat == 1 && master <= 7 {
		master = min((master+1)*16, 127)
	} else if master == 2 {
		master = 32
	} else if master == 18 {
		master = 160
	}
	p.stereo, p.master = master&128 != 0, max(int(master&127), 16)
	if m.Version >= 0x1310 && m.Version>>12 == 1 && (m.gusVoices == 24 || m.gusVoices == 32) {
		p.gusVoices = int(m.gusVoices)
	}
	for i := range p.pan {
		p.pan[i] = 7
		if p.stereo {
			p.pan[i] = 3
			if i >= 8 {
				p.pan[i] = 12
			}
		}
	}
	if p.stereo && m.HasPan {
		// ST3 copies the pan table to physical channels before processing
		// packed pattern channel assignments.
		for i := range p.pan {
			if m.Pan[i]&32 != 0 {
				p.pan[i] = int(m.Pan[i] & 15)
			}
		}
	}
	for i, sample := range m.Samples {
		p.bank[i] = makeHardwareSample(sample, m.SampleFormat == 1)
	}
	return p
}

// The tracker owns this single bus voice and advances it between tick edits.
// Native hardware mixes all channel values before it performs interpolation.
type hardwareInstrument[T audio.Sample] struct{ pcm *hardwarePCM }

func (i hardwareInstrument[T]) NewVoice(format audio.Format) (synth.Voice[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	left := -1
	if len(format.Layout) == 2 {
		for ch, speaker := range format.Layout {
			if speaker == audio.FrontLeft {
				left = ch
			}
		}
	}
	if left < 0 && len(format.Layout) != 1 {
		return nil, fmt.Errorf("%w: native S3M requires mono or front stereo", audio.ErrFormat)
	}
	v := &hardwareVoice[T]{
		format: format.Clone(),
		left:   left,
		pcm:    i.pcm,
	}
	if i.pcm.card == GravisClock {
		i.pcm.gus = newGUS(i.pcm, format.RateHz)
		v.sample = i.pcm.gus.sample
	} else {
		sb := newSBPro(i.pcm, format.RateHz)
		v.sample = sb.sample
	}
	if format.Encoding.Kind != audio.FloatPCM {
		v.scale = math.Ldexp(1, format.Encoding.Bits-1)
		if format.Encoding.Kind == audio.UnsignedPCM {
			v.midpoint = v.scale
		}
	}
	return v, nil
}

type hardwareVoice[T audio.Sample] struct {
	format          audio.Format
	pcm             *hardwarePCM
	sample          func() st3sinc.Frame
	left            int
	scale, midpoint float64
	active          bool
}

func (v *hardwareVoice[T]) PCMFormat() audio.Format { return v.format.Clone() }
func (v *hardwareVoice[T]) Active() bool            { return v.active }

func (v *hardwareVoice[T]) Schedule(event synth.VoiceEvent) error {
	switch event.Control.(type) {
	case synth.Trigger:
		v.active = true
	case synth.Cut:
		v.active = false
	default:
		return errors.New("unsupported native S3M bus control")
	}
	return nil
}

func (v *hardwareVoice[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(v.format.Layout) {
		return 0, audio.ErrFormat
	}
	frames := dst.Frames()
	for i := range frames {
		var pair st3sinc.Frame
		if v.active {
			pair = v.sample()
			if v.pcm.adlib {
				pair[0] *= 2.0 / 3.0
				pair[1] *= 2.0 / 3.0
			}
		}
		if v.left < 0 {
			dst[0][i] = v.encode(float64(pair[0]+pair[1]) * .5)
		} else {
			dst[v.left][i] = v.encode(float64(pair[0]))
			dst[1-v.left][i] = v.encode(float64(pair[1]))
		}
	}
	return frames, nil
}

func (v *hardwareVoice[T]) encode(sample float64) T {
	if v.scale == 0 {
		return T(sample)
	}
	return T(min(max(math.Round(sample*v.scale), -v.scale), v.scale-1) + v.midpoint)
}
