package mod

import (
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"slices"
	"sort"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/fourier"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

// Paula plays an initial DMA range, then loads the most recently written
// pointer and length at each subsequent boundary. Keep one voice per DMA
// channel so changing its registers preserves the current range and filter.
type modMixer[T audio.Sample] struct {
	clips   [slots + 1]dmaClip
	reload  [channels]dmaRange
	initial [channels]dmaRange
	voices  [channels]*modVoice[T]
	clockHz float64
	amiga   bool
	led     bool
}

type dmaClip struct {
	source, data []int8
	repeat       dmaRange
	changed      bool
}

type dmaRange struct {
	start, end int64
	slot       uint8
}

var silentDMA = dmaRange{end: 2}

func newMODMixer[T audio.Sample](m *Module, amiga bool) (*modMixer[T], error) {
	mixer := &modMixer[T]{amiga: amiga, clockHz: paulaClock}
	mixer.clips[0].data = []int8{0, 0}
	for i, sample := range m.Samples {
		n := sample.PCM.Frames()
		if n == 0 {
			mixer.clips[i+1].repeat = silentDMA
			continue
		}
		if len(sample.PCM) != 1 {
			return nil, fmt.Errorf("MOD sample %d must be mono", i+1)
		}
		slot := uint8(i + 1)
		clip := &mixer.clips[slot]
		clip.source = make([]int8, n)
		for j, pcm := range sample.PCM[0] {
			if math.IsNaN(pcm) || math.IsInf(pcm, 0) {
				return nil, fmt.Errorf("MOD sample %d contains a nonfinite value", slot)
			}
			clip.source[j] = int8(max(-128, min(127, math.Round(pcm*128))))
		}
		repeatEnd := sample.LoopStart + max(sample.LoopLength, 2)
		clip.repeat = silentDMA
		if sample.LoopStart >= 0 && repeatEnd <= int64(n) {
			clip.repeat = dmaRange{slot: slot, start: sample.LoopStart, end: repeatEnd}
		} else if sample.LoopLength > 2 {
			return nil, fmt.Errorf("MOD sample %d has an invalid loop range", slot)
		}
		if sample.LoopStart+sample.LoopLength <= 2 && n >= 2 {
			// A one-word reload is silent after ProTracker clears this word.
			clear(clip.source[:2])
		}
		clip.data = slices.Clone(clip.source)
	}
	mixer.reset()
	return mixer, nil
}

func (m *modMixer[T]) reset() {
	clear(m.voices[:])
	for i := range m.reload {
		m.reload[i], m.initial[i] = silentDMA, silentDMA
	}
	for i := 1; i < len(m.clips); i++ {
		clip := &m.clips[i]
		if clip.changed {
			copy(clip.data, clip.source)
			clip.changed = false
		}
	}
	m.led = false
}

func (m *modMixer[T]) instruments() map[sequencer.InstrumentID]synth.Instrument[T] {
	bank := make(map[sequencer.InstrumentID]synth.Instrument[T], channels)
	for ch := range channels {
		bank[sequencer.InstrumentID(ch+1)] = modInstrument[T]{mixer: m, channel: sequencer.ChannelID(ch)}
	}
	return bank
}

func (m *modMixer[T]) selectSample(ch sequencer.ChannelID, slot uint8) {
	m.reload[ch] = m.clips[slot].repeat
}

func (m *modMixer[T]) canRestartEmpty(ch sequencer.ChannelID, slot uint8) bool {
	voice := m.voices[ch]
	loop := m.clips[slot].repeat
	return voice != nil && voice.active && voice.window == silentDMA && loop.end-loop.start > 2
}

func (m *modMixer[T]) trigger(ctx *sequencer.TickContext, ch sequencer.ChannelID, slot uint8,
	period, volume int, start, end int64,
) error {
	window := silentDMA
	if slot != 0 && start >= 0 && end > start && end <= int64(len(m.clips[slot].data)) {
		window = dmaRange{slot: slot, start: start, end: end}
	}
	m.initial[ch] = window
	trigger := synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: m.clockHz / (float64(period) * float64(ctx.RateHz())),
		},
		Gain:              float64(volume) / 64,
		OffsetSourceFrame: window.start,
	}
	if voice, ok := ctx.ForegroundVoice(ch); ok {
		return ctx.Emit(voice, synth.VoiceEvent{Frame: ctx.Frame(), Control: trigger})
	}
	_, err := ctx.StartVoice(ch, sequencer.InstrumentID(ch+1), trigger, sequencer.CutPrior)
	return err
}

func (m *modMixer[T]) setLEDFilter(enabled bool) {
	if m.led == enabled {
		return
	}
	for _, v := range m.voices {
		if v != nil {
			v.filter.reset()
		}
	}
	m.led = enabled
}

func (m *modMixer[T]) invertLoopByte(slot uint8, sourceFrame int64) {
	clip := &m.clips[slot]
	if slot != 0 && sourceFrame >= 0 && sourceFrame < int64(len(clip.data)) {
		clip.data[sourceFrame] = ^clip.data[sourceFrame]
		clip.changed = true
	}
}

type modInstrument[T audio.Sample] struct {
	mixer   *modMixer[T]
	channel sequencer.ChannelID
}

func (i modInstrument[T]) NewVoice(format audio.Format) (synth.Voice[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	pan := [channels]float64{-1, 1, 1, -1}
	left, err := modLeftChannel(format.Layout)
	if err != nil {
		return nil, err
	}
	filterRate := float64(format.RateHz)
	if i.mixer.amiga {
		filterRate *= 2
	}
	voice := &modVoice[T]{
		mixer:   i.mixer,
		channel: i.channel,
		format:  format.Clone(),
		left:    left,
		pan:     pan[i.channel],
		filter:  newLEDFilter(filterRate),
	}
	if format.Encoding.Kind != audio.FloatPCM {
		voice.half = math.Ldexp(1, format.Encoding.Bits-1)
		if format.Encoding.Kind == audio.UnsignedPCM {
			voice.midpoint = voice.half
		}
	}
	i.mixer.voices[i.channel] = voice
	return voice, nil
}

func modLeftChannel(layout audio.Layout) (int, error) {
	switch {
	case len(layout) == 1:
		return 0, nil
	case len(layout) == 2 && layout[0] == audio.FrontLeft && layout[1] == audio.FrontRight:
		return 0, nil
	case len(layout) == 2 && layout[0] == audio.FrontRight && layout[1] == audio.FrontLeft:
		return 1, nil
	default:
		return 0, fmt.Errorf("%w: MOD voice requires mono or front stereo", audio.ErrFormat)
	}
}

type modVoice[T audio.Sample] struct {
	mixer   *modMixer[T]
	channel sequencer.ChannelID
	format  audio.Format
	left    int
	pan     float64
	filter  ledFilter

	frame    int64
	events   []dmaEvent
	active   bool
	window   dmaRange
	cursor   float64
	step     float64
	gain     float64
	half     float64
	midpoint float64

	// Native DMA reads whole words. Changes to PCM memory after this read
	// are visible only after a new word is loaded.
	word         [2]int8
	wordIndex    int
	nextByte     float64
	interval     float64
	nextInterval float64
	restartAge   float64
	starting     bool
	output       float64
	blep         [blepLength]float64
	blepSlot     int
	decim        [decimatorHistory]float64
	decimSlot    int
}

type dmaEvent struct {
	event  synth.VoiceEvent
	window dmaRange
}

func (v *modVoice[T]) PCMFormat() audio.Format { return v.format.Clone() }

func (v *modVoice[T]) Active() bool { return v.active }

func (v *modVoice[T]) Schedule(e synth.VoiceEvent) error {
	if e.Frame < v.frame || e.Frame == math.MaxInt64 {
		return fmt.Errorf("MOD voice control frame %d is outside the remaining timeline", e.Frame)
	}
	pending := dmaEvent{event: e}
	switch control := e.Control.(type) {
	case synth.Trigger:
		pending.window = v.mixer.initial[v.channel]
		if !validMODPitch(control.Pitch) || !(control.Gain >= 0 && control.Gain <= 1) {
			return errors.New("invalid MOD trigger pitch or gain")
		}
	case synth.SetPitch:
		if !validMODPitch(control.Pitch) {
			return errors.New("invalid MOD pitch")
		}
	case synth.SetGain:
		if !(control.Gain >= 0 && control.Gain <= 1) {
			return errors.New("invalid MOD gain")
		}
	case synth.SetPan:
		if !(control.Pan >= -1 && control.Pan <= 1) {
			return errors.New("invalid MOD pan")
		}
	case synth.Cut, synth.Release:
	default:
		return fmt.Errorf("unsupported MOD voice control %T", e.Control)
	}
	if e.Frame == v.frame && (len(v.events) == 0 || v.events[0].event.Frame > v.frame) {
		v.apply(pending)
		return nil
	}
	index := sort.Search(len(v.events), func(i int) bool {
		return v.events[i].event.Frame > e.Frame
	})
	v.events = slices.Insert(v.events, index, pending)
	return nil
}

func validMODPitch(pitch synth.Pitch) bool {
	return pitch.Kind == synth.PitchSampleStep && pitch.Value > 0 && !math.IsInf(pitch.Value, 0)
}

func (v *modVoice[T]) apply(e dmaEvent) {
	switch c := e.event.Control.(type) {
	case synth.Trigger:
		if v.mixer.amiga {
			// Paula's DMA restart resets the period counter. The
			// reconstruction correction uses the old counter age if
			// it still falls within the last oversampled frame.
			v.restartAge = 1
			if v.active {
				if v.nextByte <= 0 {
					v.restartAge = -v.nextByte / v.interval * v.nextInterval
				} else {
					v.restartAge = v.interval - v.nextByte
				}
			}
			v.starting = true
		}
		v.window, v.cursor = e.window, float64(e.window.start)
		v.step, v.gain, v.active = c.Pitch.Value, c.Gain, true
		v.nextByte, v.wordIndex = 0, len(v.word)
		if v.mixer.amiga {
			v.interval = v.sampleInterval()
			v.nextInterval = v.interval
		}
	case synth.SetPitch:
		v.step = c.Pitch.Value
	case synth.SetGain:
		v.gain = c.Gain
	case synth.SetPan:
		v.pan = c.Pan
	case synth.Cut, synth.Release:
		v.active = false
		v.output = 0
		clear(v.blep[:])
		clear(v.decim[:])
		v.filter.reset()
	}
}

func (v *modVoice[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	frames := dst.Frames()
	if len(dst) != len(v.format.Layout) {
		return 0, fmt.Errorf("%w: MOD voice buffer does not match the output format", audio.ErrFormat)
	}
	if int64(frames) > math.MaxInt64-v.frame {
		return 0, errors.New("MOD voice frame position overflow")
	}
	nextEvent := 0
	for i := range frames {
		for nextEvent < len(v.events) && v.events[nextEvent].event.Frame == v.frame {
			v.apply(v.events[nextEvent])
			nextEvent++
		}
		var level float64
		if v.active {
			if v.mixer.amiga {
				level = v.nativeSample() * 0.5
			} else {
				level = v.filterSample(v.linearSample())
			}
		}
		if len(dst) == 1 {
			dst[0][i] = v.encode(level)
		} else {
			dst[v.left][i] = v.encode(level * (1 - max(0, v.pan)))
			dst[1-v.left][i] = v.encode(level * (1 + min(0, v.pan)))
		}
		v.frame++
	}
	v.events = slices.Delete(v.events, 0, nextEvent)
	return frames, nil
}

func (v *modVoice[T]) encode(level float64) T {
	if v.half != 0 {
		return T(max(-v.half, min(v.half-1, math.Round(v.half*level))) + v.midpoint)
	}
	return T(level)
}

func (v *modVoice[T]) linearSample() float64 {
	i := int64(v.cursor)
	clip := v.mixer.clips[v.window.slot].data
	a := float64(clip[i])
	var b float64
	if i+1 < v.window.end {
		b = float64(clip[i+1])
	} else {
		reload := v.mixer.reload[v.channel]
		b = float64(v.mixer.clips[reload.slot].data[reload.start])
		if reload == silentDMA || reload.slot == v.window.slot && reload.start == 0 && reload.end == 2 {
			// Unchanged one-shots end on their last byte in the linear
			// calibration model, before the silent DMA range takes over.
			b = a
		}
	}
	level := (a + (b-a)*(v.cursor-float64(i))) * v.gain / 128
	next := v.cursor + v.step
	if next >= float64(v.window.end) {
		overrun := next - float64(v.window.end)
		v.window = v.mixer.reload[v.channel]
		next = float64(v.window.start) + math.Mod(overrun, float64(v.window.end-v.window.start))
	}
	v.cursor = next
	return level
}

func (v *modVoice[T]) nativeSample() float64 {
	v.appendDACSample()
	level := v.decim[(v.decimSlot-1-decimatorCenter)&(decimatorHistory-1)] * halfband[decimatorCenter]
	for i := 0; i < decimatorTaps; i += 2 {
		level += v.decim[(v.decimSlot-1-i)&(decimatorHistory-1)] * halfband[i]
	}
	v.appendDACSample()
	return level
}

func (v *modVoice[T]) filterSample(level float64) float64 {
	if v.mixer.led {
		return v.filter.process(level)
	}
	return level
}

func (v *modVoice[T]) sampleInterval() float64 {
	// Match the ProTracker profile's minimum playback period.
	maxStep := v.mixer.clockHz / (113 * float64(v.format.RateHz))
	return 2 / min(v.step, maxStep)
}

func (v *modVoice[T]) appendDACSample() {
	for v.nextByte <= 0 {
		if v.wordIndex == len(v.word) {
			v.fetchWord()
		}
		level := float64(v.word[v.wordIndex]) * v.gain / 128
		v.wordIndex++
		age := -v.nextByte
		if v.starting {
			age, v.starting = v.restartAge, false
		}
		if delta := level - v.output; delta != 0 {
			if age < 1 {
				v.addStep(delta, age)
			}
			v.output = level
		}
		// Carry the fractional progress into the latched period.
		// The audible edge above still uses the old period's age.
		v.nextByte = (v.nextByte/v.interval + 1) * v.nextInterval
		v.interval = v.nextInterval
	}
	v.nextByte--
	if v.nextByte <= 0 {
		// Latch the new period before rendering the next DMA byte.
		v.nextInterval = v.sampleInterval()
	}
	level := v.output + v.blep[v.blepSlot]
	v.blep[v.blepSlot] = 0
	v.blepSlot = (v.blepSlot + 1) % blepLength
	v.decim[v.decimSlot] = v.filterSample(level)
	v.decimSlot = (v.decimSlot + 1) & (decimatorHistory - 1)
}

func (v *modVoice[T]) fetchWord() {
	if v.cursor >= float64(v.window.end) {
		v.window = v.mixer.reload[v.channel]
		v.cursor = float64(v.window.start)
	}
	i := int64(v.cursor)
	clip := v.mixer.clips[v.window.slot].data
	v.word[0], v.word[1] = clip[i], 0
	if i+1 < v.window.end {
		v.word[1] = clip[i+1]
	}
	v.cursor += 2
	v.wordIndex = 0
}

const (
	blepLength       = 16
	blepPhases       = 64
	decimatorTaps    = 59
	decimatorCenter  = decimatorTaps / 2
	decimatorHistory = 64
)

var (
	bandlimitedStep = stepResidual()
	halfband        = halfbandCoefficients()
)

// Produce a minimum-phase bandlimited step using the real cepstrum of a
// windowed sinc. See Eli Brandt, "Hard Sync Without Aliasing" (ICMC 2001).
func stepResidual() [blepLength*blepPhases + 1]float64 {
	var table [blepLength*blepPhases + 1]float64
	const center = blepLength / 2
	const cutoff = 0.45
	impulse := make([]complex128, blepLength*blepPhases*4)
	for i := range len(table) {
		t := float64(i)/blepPhases - center
		impulse[i] = complex(windowedSinc(t, center, cutoff), 0)
	}
	logResponse := fourier.FFT(impulse)
	for i, value := range logResponse {
		logResponse[i] = complex(math.Log(max(1e-8, cmplx.Abs(value))), 0)
	}
	cepstrum := fourier.IFFT(logResponse)
	for i := 1; i < len(cepstrum)/2; i++ {
		cepstrum[i] *= 2
	}
	clear(cepstrum[len(cepstrum)/2+1:])
	response := fourier.FFT(cepstrum)
	for i, value := range response {
		response[i] = cmplx.Exp(value)
	}
	minimumPhase := fourier.IFFT(response)
	var sum float64
	for i := 1; i < len(table); i++ {
		sum += real(minimumPhase[i-1])
		table[i] = sum
	}
	for i := range table {
		table[i] = table[i]/sum - 1
	}
	return table
}

// The half-band FIR removes the unused upper half of the 2x DAC render.
func halfbandCoefficients() [decimatorTaps]float64 {
	var coeffs [decimatorTaps]float64
	var sum float64
	for i := 0; i < len(coeffs); i += 2 {
		coeffs[i] = windowedSinc(float64(i-decimatorCenter), decimatorCenter, 0.25)
		sum += coeffs[i]
	}
	for i := 0; i < len(coeffs); i += 2 {
		coeffs[i] /= 2 * sum
	}
	coeffs[decimatorCenter] = 0.5
	return coeffs
}

func windowedSinc(t, center, cutoff float64) float64 {
	if t == 0 {
		return 2 * cutoff
	}
	phase := math.Pi * t / center
	window := 0.42 + 0.5*math.Cos(phase) + 0.08*math.Cos(2*phase)
	return window * math.Sin(2*math.Pi*cutoff*t) / (math.Pi * t)
}

func (v *modVoice[T]) addStep(delta, age float64) {
	offset := age * blepPhases
	index, fraction := int(offset), offset-float64(int(offset))
	for tap, slot := index, v.blepSlot; tap < len(bandlimitedStep)-1; tap += blepPhases {
		a, b := bandlimitedStep[tap], bandlimitedStep[tap+1]
		v.blep[slot] += delta * (a + fraction*(b-a))
		slot = (slot + 1) % blepLength
	}
}

// The Amiga LED filter is a unity-gain Sallen-Key low pass. For the A500
// rev 6A and A1200 rev 1D4 the resistors are both 10 kOhm and the capacitors
// are 6800 pF and 3900 pF. Apply the bilinear transform at the output rate.
type ledFilter struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func newLEDFilter(rate float64) ledFilter {
	const r1, r2 = 10000.0, 10000.0
	const c1, c2 = 6.8e-9, 3.9e-9
	const linear = (r1 + r2) * c2
	const square = r1 * r2 * c1 * c2
	frequency := 1 / (2 * math.Pi * math.Sqrt(square))
	if frequency >= rate/2 {
		return ledFilter{b0: 1}
	}
	k := 1 / (math.Sqrt(square) * math.Tan(math.Pi*frequency/rate))
	norm := 1 + linear*k + square*k*k
	b0 := 1 / norm
	return ledFilter{
		b0: b0,
		b1: 2 * b0,
		b2: b0,
		a1: (2 - 2*square*k*k) / norm,
		a2: (1 - linear*k + square*k*k) / norm,
	}
}

func (f *ledFilter) reset() {
	f.z1, f.z2 = 0, 0
}

func (f *ledFilter) process(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}
