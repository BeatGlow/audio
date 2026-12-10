package synth

import (
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/midi"
)

// Bank is an instrument bank for [Renderer]. The banks come from this package
// and its loader packages.
type Bank interface {
	// newEngine returns a fresh sound engine rendering at rateHz.
	newEngine(rateHz int) engine
}

// DefaultBank returns the built-in General MIDI bank: the Freedoom GENMIDI
// instruments on an emulated YM3812 (OPL2) chip.
func DefaultBank() Bank { return oplGMBank{} }

// synthBlockFrames is the largest number of frames rendered in one engine call.
const synthBlockFrames = 512

// Renderer renders MIDI 1.0 channel messages with a [Bank]. Callers serialize
// scheduling and reads.
type Renderer[T audio.Sample] struct {
	format       audio.Format
	engine       engine
	half, offset float64
	front        int

	frame    int64
	last     int64 // frame of the latest scheduled message.
	events   []synthEvent
	next     int
	mixL     [synthBlockFrames]float32
	mixR     [synthBlockFrames]float32
	channels int
	state    channelBank
}

type synthEvent struct {
	frame int64
	m     midi.Message
	sysex []byte // a complete system exclusive message, or nil for m.
}

// NewRenderer returns a renderer that renders PCM in format, which needs a mono or
// front stereo layout. The sound engine of bank mixes down to stereo.
func NewRenderer[T audio.Sample](format audio.Format, bank Bank) (*Renderer[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	front, err := frontLeftChannel(format.Layout)
	if err != nil {
		return nil, err
	}
	if bank == nil {
		return nil, invalidf("nil bank")
	}
	half, offset := pcmLevels(format.Encoding)
	s := &Renderer[T]{
		format:   format.Clone(),
		engine:   bank.newEngine(format.RateHz),
		half:     half,
		offset:   offset,
		front:    front,
		channels: len(format.Layout),
	}
	s.state.reset()
	s.state.initPresets(s.engine)
	return s, nil
}

// PCMFormat returns the output format.
func (s *Renderer[T]) PCMFormat() audio.Format { return s.format.Clone() }

// Schedule queues a channel voice message at a zero-based output frame.
// Frames must not decrease between calls. Messages at the same frame apply
// in scheduling order, before that frame is rendered. Note on with velocity
// zero is a note off. The synth applies notes, program changes, pitch bend
// and these controllers: modulation (1), volume (7), pan (10), expression
// (11), sustain (64), sostenuto (66), RPN selection (101, 100) with data
// entry (6, 38) for the pitch bend range, all sound off (120), reset all
// controllers (121) and all notes off (123 to 127). The pitch bend range
// defaults to 2 semitones. Other messages are accepted and ignored.
func (s *Renderer[T]) Schedule(frame int64, m midi.Message) error {
	if !m.IsChannel() || !m.Valid() {
		return invalidMessage(m)
	}
	if err := s.checkFrame(frame); err != nil {
		return err
	}
	s.last = frame
	s.events = append(s.events, synthEvent{frame: frame, m: m})
	return nil
}

// ScheduleSysEx queues a system exclusive message, 0xF0 to 0xF7, at a
// zero-based output frame, under the same frame rules as Schedule: frames
// must not decrease across Schedule and ScheduleSysEx calls, and messages at
// the same frame apply in scheduling order. The data is copied.
//
// The synth knows the reset messages General MIDI System On (F0 7E id 09 01
// F7), General MIDI 2 System On (09 03), GS Reset (F0 41 id 42 12 40 00 7F 00
// 41 F7) and XG System On (F0 43 1n 4C 00 00 7E 00 F7), each with any device
// ID or n. They silence all voices and return every channel to its power-on
// state: program 0, default controllers, a bend range of 2 semitones and no
// pedals. The frame position and queued messages stay. General MIDI System
// Off and every other system exclusive message are accepted and ignored.
func (s *Renderer[T]) ScheduleSysEx(frame int64, data []byte) error {
	if err := validateSysEx(data); err != nil {
		return err
	}
	if err := s.checkFrame(frame); err != nil {
		return err
	}
	s.last = frame
	s.events = append(s.events, synthEvent{frame: frame, sysex: slices.Clone(data)})
	return nil
}

func (s *Renderer[T]) apply(m midi.Message) { s.state.apply(s.engine, m) }

func (s *Renderer[T]) applyEvent(e *synthEvent) {
	if e.sysex != nil {
		s.state.sysex(s.engine, e.sysex)
		return
	}
	s.apply(e.m)
}

// ReadFrames renders the next frames. It never returns io.EOF; the caller
// decides when a song ends.
func (s *Renderer[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != s.channels {
		return 0, fmt.Errorf("synth: %w: synth buffer has wrong channel count", audio.ErrFormat)
	}
	frames := dst.Frames()
	if int64(frames) > math.MaxInt64-1-s.frame {
		return 0, invalidf("frame position overflow")
	}
	for written := 0; written < frames; {
		for s.next < len(s.events) && s.events[s.next].frame <= s.frame {
			s.applyEvent(&s.events[s.next])
			s.next++
		}
		if s.next == len(s.events) {
			s.events, s.next = s.events[:0], 0
		}
		block := min(frames-written, synthBlockFrames)
		if s.next < len(s.events) {
			block = int(min(int64(block), s.events[s.next].frame-s.frame))
		}
		s.engine.render(s.mixL[:block], s.mixR[:block])
		for ch, plane := range dst {
			mix := s.mixR[:block]
			if ch == s.front {
				mix = s.mixL[:block]
			}
			out := plane[written : written+block]
			for i, v := range mix {
				value := float64(v)
				if s.half != 0 {
					value = roundIntegerPCM(s.half*value, s.half, s.offset)
				}
				out[i] = T(value)
			}
		}
		written += block
		s.frame += int64(block)
	}
	return frames, nil
}

// Active reports whether any voice is still sounding.
func (s *Renderer[T]) Active() bool { return s.engine.active() }

// Reset silences every voice, clears queued messages and restores the
// channel defaults and frame zero.
func (s *Renderer[T]) Reset() {
	s.engine.reset()
	s.state.reset()
	s.state.initPresets(s.engine)
	s.frame, s.last = 0, 0
	clear(s.events)
	s.events, s.next = s.events[:0], 0
}

// checkFrame enforces the frame order of Schedule and ScheduleSysEx.
func (s *Renderer[T]) checkFrame(frame int64) error {
	if frame < s.frame || frame < s.last || frame == math.MaxInt64 {
		return invalidf("message frame %d is before frame %d", frame, max(s.frame, s.last))
	}
	return nil
}
