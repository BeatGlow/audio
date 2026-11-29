package synth

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/pcmformat"
	"github.com/BeatGlow/audio/internal/pcmmix"
)

const scoreBlockFrames = 256

// Note plays a pitch in Hertz at a linear gain in [0, 1]. Zero frequency
// and gain describe a rest. Notes that span no output frames are skipped.
type Note struct {
	Duration    time.Duration
	FrequencyHz float64
	Gain        float64
}

// Silence advances a track without interrupting its release tail.
func Silence(duration time.Duration) Note { return Note{Duration: duration} }

// Track plays notes in order on one voice of its instrument.
type Track[T audio.Sample] struct {
	Instrument Instrument[T]
	Notes      []Note
}

// Sequencer renders a fixed-duration mix of tracks that share a frame origin.
type Sequencer[T audio.Sample] struct {
	format    audio.Format
	voices    []Voice[T]
	remaining int64
	failure   error

	mix                        pcmmix.Sum[T]
	input, readView, writeView audio.Buffer[T]
	blockFrames                int
}

// NewSequencer opens one voice per track. Note boundaries and the exclusive
// score end are rounded down from cumulative durations at the output rate.
// Notes extending past the score end are truncated. Include any desired
// release tail in duration.
func NewSequencer[T audio.Sample](
	format audio.Format, duration time.Duration, tracks ...Track[T],
) (*Sequencer[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	end, ok := pcmformat.FrameAt(duration, format.RateHz)
	if !ok {
		return nil, errors.New("invalid score duration")
	}
	s := &Sequencer[T]{format: format.Clone(), remaining: end, voices: make([]Voice[T], len(tracks))}
	for i, track := range tracks {
		if track.Instrument == nil {
			return nil, fmt.Errorf("track %d has no instrument", i+1)
		}
		voice, err := track.Instrument.NewVoice(format.Clone())
		if err != nil {
			return nil, fmt.Errorf("open track %d voice: %w", i+1, err)
		}
		if voice == nil || !format.Equal(voice.PCMFormat()) {
			return nil, fmt.Errorf("%w: track %d voice must match the score", audio.ErrFormat, i+1)
		}
		if err := scheduleTrack(voice, format.RateHz, duration, end, track.Notes); err != nil {
			return nil, fmt.Errorf("track %d: %w", i+1, err)
		}
		s.voices[i] = voice
	}
	if end == 0 {
		return s, nil
	}
	channels := len(format.Layout)
	s.blockFrames = int(min(scoreBlockFrames, end))
	if s.blockFrames > math.MaxInt/channels {
		return nil, errors.New("score mix block is too large")
	}
	s.mix = pcmmix.New[T](len(format.Layout), format.Encoding.Bits, format.Encoding.Kind == audio.FloatPCM, format.Encoding.Kind == audio.UnsignedPCM, s.blockFrames)
	s.input = make(audio.Buffer[T], channels)
	s.readView, s.writeView = make(audio.Buffer[T], channels), make(audio.Buffer[T], channels)
	samples := make([]T, s.blockFrames*channels)
	for ch := range s.input {
		offset := ch * s.blockFrames
		s.input[ch] = samples[offset : offset+s.blockFrames : offset+s.blockFrames]
	}
	return s, nil
}

func scheduleTrack[T audio.Sample](
	voice Voice[T], rate int, duration time.Duration, end int64, notes []Note,
) error {
	var elapsed time.Duration
	var start int64
	for i, note := range notes {
		rest := note.FrequencyHz == 0 && note.Gain == 0
		if note.Duration < 0 || (!rest && (!positiveFinite(note.FrequencyHz) || !inRange(note.Gain, 0, 1))) {
			return fmt.Errorf("invalid note %d", i+1)
		}
		elapsed += min(duration-elapsed, note.Duration)
		next, _ := pcmformat.FrameAt(elapsed, rate)
		if !rest && next > start {
			pitch := Pitch{Kind: PitchHz, Value: note.FrequencyHz}
			if err := voice.Schedule(TriggerAt(start, pitch, note.Gain, 0)); err != nil {
				return fmt.Errorf("trigger note %d: %w", i+1, err)
			}
			if next < end {
				if err := voice.Schedule(ReleaseAt(next)); err != nil {
					return fmt.Errorf("release note %d: %w", i+1, err)
				}
			}
		}
		start = next
	}
	return nil
}

// PCMFormat returns the format used by all voices and the rendered mix.
func (s *Sequencer[T]) PCMFormat() audio.Format { return s.format.Clone() }

// ReadFrames fills the caller's planes up to the exclusive score end. The
// final read may return PCM together with io.EOF. A voice error terminates
// the score after any blocks already delivered by this call.
func (s *Sequencer[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if s.failure != nil {
		return 0, s.failure
	}
	if s.remaining == 0 {
		return 0, io.EOF
	}
	if len(dst) != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: score buffer has wrong channel count", audio.ErrFormat)
	}
	frames := int(min(int64(dst.Samples()), s.remaining))
	for written := 0; written < frames; {
		block := min(frames-written, s.blockFrames)
		if err := s.renderBlock(dst, written, block); err != nil {
			s.failure = err
			return written, err
		}
		written += block
		s.remaining -= int64(block)
	}
	if s.remaining == 0 {
		return frames, io.EOF
	}
	return frames, nil
}

func (s *Sequencer[T]) renderBlock(dst audio.Buffer[T], start, frames int) error {
	s.mix.Reset()
	for i, voice := range s.voices {
		if voice == nil {
			continue
		}
		n, err := s.readVoice(voice, frames)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return fmt.Errorf("read track %d: %w", i+1, err)
			}
			s.voices[i] = nil
		}
		s.mix.Add(s.input, n)
	}
	for ch, plane := range dst {
		s.writeView[ch] = plane[start : start+frames : start+frames]
	}
	s.mix.Render(s.writeView, frames)
	return nil
}

func (s *Sequencer[T]) readVoice(voice Voice[T], frames int) (int, error) {
	for filled := 0; ; {
		for ch, plane := range s.input {
			s.readView[ch] = plane[filled:frames:frames]
		}
		n, err := voice.ReadFrames(s.readView)
		if n < 0 || n > frames-filled {
			return filled, errors.New("invalid voice frame count")
		}
		filled += n
		if err != nil || filled == frames {
			return filled, err
		}
		if n == 0 {
			return filled, io.ErrNoProgress
		}
	}
}
