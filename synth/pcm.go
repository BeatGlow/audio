package synth

import (
	"math"

	"github.com/BeatGlow/audio"
)

// LoopMode determines how a sample cursor moves at the end of a loop.
// With LoopPingPongExclusiveEnd, linear interpolation holds the last sample
// through the upper turn.
type LoopMode uint8

const (
	LoopForward              LoopMode = iota // Wrap to the start at the end.
	LoopPingPong                             // Reverse direction at the endpoints.
	LoopPingPongExclusiveEnd                 // Reflect at the exclusive end.
)

// SampleLoop describes a half-open range of source frames.
type SampleLoop struct {
	StartFrame int64 // first source frame of the loop.
	EndFrame   int64 // source frame after the loop, exclusive.
	Mode       LoopMode
}

// PCMPanLaw determines the left and right gains of stereo PCM output.
type PCMPanLaw uint8

const (
	PCMLinearBalance PCMPanLaw = iota // Keep the favored channel at unity gain.
	PCMSquareRootPan                  // Distribute constant power across both channels.
)

// PCMMixer selects interpolation and stereo gain behavior for a PCM clip.
// PCMImpulseTracker uses cubic interpolation, linear panning, and inverted
// output polarity to reproduce the Impulse Tracker WAV driver.
type PCMMixer uint8

const (
	PCMLinear         PCMMixer = iota // Linear interpolation and separate stereo attenuation.
	PCMImpulseTracker                 // Impulse Tracker WAV mixer.
)

// PCMInstrumentConfig describes a pitched PCM clip. Envelope controls volume,
// PanEnvelope adds to the channel pan, and PitchEnvelope offsets pitch in
// semitones. A nil volume envelope releases the voice immediately.
type PCMInstrumentConfig[Stored audio.Sample] struct {
	Samples       audio.Buffer[Stored]
	Format        audio.Format
	RootHz        float64
	Envelope      Envelope
	PanEnvelope   Envelope
	PanLaw        PCMPanLaw
	PitchEnvelope Envelope
	Loop          *SampleLoop
	SustainLoop   *SampleLoop
	Mixer         PCMMixer
	TrackerMono   bool
	// DeclickSampleEnd decays the final sample after a linear PCM clip ends.
	DeclickSampleEnd bool
}

// PCMInstrument is a reusable mono or front-stereo clip.
type PCMInstrument[T, Stored audio.Sample] struct {
	pcmClip
	envelopes   [envelopeCount]Envelope
	mixer       PCMMixer
	trackerMono bool
	declickEnd  bool
}

type pcmClip struct {
	samples    audio.Buffer[float64]
	sourceRate int
	sourceLeft int
	rootHz     float64
	panLaw     PCMPanLaw
	loop       *SampleLoop
	sustain    *SampleLoop
}

// NewPCMInstrument validates and copies a clip into normalized PCM.
func NewPCMInstrument[T, Stored audio.Sample](
	config PCMInstrumentConfig[Stored],
) (*PCMInstrument[T, Stored], error) {
	if err := audio.ValidateFormat[Stored](config.Format); err != nil {
		return nil, err
	}
	left, err := frontLeftChannel(config.Format.Layout)
	if err != nil {
		return nil, err
	}
	if !(config.RootHz > 0) || math.IsInf(config.RootHz, 0) {
		return nil, errRootHz
	}
	if config.PanLaw > PCMSquareRootPan {
		return nil, invalidf("invalid PCM panning law")
	}
	if config.Mixer > PCMImpulseTracker {
		return nil, invalidf("invalid PCM instrument mixer")
	}
	frames := config.Samples.Frames()
	if frames == 0 || config.Samples.Channels() != len(config.Format.Layout) {
		return nil, invalidf("PCM instrument requires a nonempty clip matching its format")
	}
	loop, err := copySampleLoop(config.Loop, int64(frames))
	if err != nil {
		return nil, err
	}
	sustain, err := copySampleLoop(config.SustainLoop, int64(frames))
	if err != nil {
		return nil, err
	}
	samples := audio.NewBuffer[float64](config.Samples.Channels(), frames)
	for ch, plane := range config.Samples {
		if len(plane) != frames {
			return nil, invalidf("PCM instrument clip planes must have equal lengths")
		}
		if _, err := audio.Samples[Stored](plane).ToFloatWithEncoding(samples[ch], config.Format.Encoding); err != nil {
			return nil, err
		}
		for _, level := range samples[ch] {
			if math.IsNaN(level) || math.IsInf(level, 0) {
				return nil, invalidf("PCM instrument clip contains a nonfinite sample")
			}
		}
	}
	return &PCMInstrument[T, Stored]{
		pcmClip: pcmClip{
			samples:    samples,
			sourceRate: config.Format.RateHz,
			sourceLeft: left,
			rootHz:     config.RootHz,
			panLaw:     config.PanLaw,
			loop:       loop,
			sustain:    sustain,
		},
		envelopes:   [envelopeCount]Envelope{config.Envelope, config.PanEnvelope, config.PitchEnvelope},
		mixer:       config.Mixer,
		trackerMono: config.TrackerMono,
		declickEnd:  config.DeclickSampleEnd && config.Mixer == PCMLinear,
	}, nil
}

// SwapTrackerClipAt starts this clip at source frame zero on an active Impulse
// Tracker WAV voice. It preserves the voice's gain ramp, filter history,
// and envelopes. Held selects the sustain loop when the clip provides one.
func (i *PCMInstrument[T, Stored]) SwapTrackerClipAt(frame int64, held bool) VoiceEvent {
	return VoiceEvent{
		Frame: frame, Control: trackerClipSwap{clip: i.pcmClip, mixer: i.mixer, held: held},
	}
}

func copySampleLoop(loop *SampleLoop, frames int64) (*SampleLoop, error) {
	if loop == nil {
		return nil, nil
	}
	if loop.StartFrame < 0 || loop.EndFrame <= loop.StartFrame || loop.EndFrame > frames ||
		loop.Mode > LoopPingPongExclusiveEnd {
		return nil, invalidf("invalid PCM instrument sample loop")
	}
	copied := *loop
	return &copied, nil
}

const (
	volumeEnvelope = iota
	panEnvelope
	pitchEnvelope
	envelopeCount
)

// NewVoice allocates independent playback and envelope state. Returned PCM
// voices implement TickVoice. Stereo clips are averaged for mono output.
// Integer output rounds as [audio.RoundPCM] does, so a NaN sample renders as
// silence.
func (i *PCMInstrument[T, Stored]) NewVoice(format audio.Format) (Voice[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	left, err := frontLeftChannel(format.Layout)
	if err != nil {
		return nil, err
	}
	v := &pcmVoice[T]{
		format:      format.Clone(),
		left:        left,
		round:       audio.NewPCMRounder(format.Encoding),
		pcmClip:     i.pcmClip,
		mixer:       i.mixer,
		trackerMono: i.trackerMono,
		declickEnd:  i.declickEnd,
	}
	for target, envelope := range i.envelopes {
		if envelope == nil {
			continue
		}
		state, err := envelope.NewState(format.RateHz)
		if err != nil {
			return nil, wrapf(err, "create PCM envelope")
		}
		if state == nil {
			return nil, invalidf("PCM envelope returned no state")
		}
		v.envelopes[target] = state
	}
	return v, nil
}
