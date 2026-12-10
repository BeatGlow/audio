package sequencer

import (
	"fmt"
	"math"
	"strconv"
)

var keyNames = [...]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

// ParseNoteName parses a scientific pitch name such as C4, F#3, or Bb5.
// It accepts ASCII sharps and flats and returns a MIDI key from 0 to 127.
func ParseNoteName(name string) (uint8, error) {
	if len(name) < 2 {
		return 0, fmt.Errorf("sequencer: invalid note name %q", name)
	}
	var semitone int
	switch name[0] {
	case 'C', 'c':
		semitone = 0
	case 'D', 'd':
		semitone = 2
	case 'E', 'e':
		semitone = 4
	case 'F', 'f':
		semitone = 5
	case 'G', 'g':
		semitone = 7
	case 'A', 'a':
		semitone = 9
	case 'B', 'b':
		semitone = 11
	default:
		return 0, fmt.Errorf("sequencer: invalid note name %q", name)
	}
	i := 1
	switch name[i] {
	case '#':
		semitone++
		i++
	case 'b':
		semitone--
		i++
	}
	octave, err := strconv.Atoi(name[i:])
	if err != nil || octave < -2 || octave > 9 {
		return 0, fmt.Errorf("sequencer: invalid note octave in %q", name)
	}
	key := (octave+1)*12 + semitone
	if key < 0 || key > 127 {
		return 0, fmt.Errorf("sequencer: note %q is outside the MIDI range", name)
	}
	return uint8(key), nil
}

// FormatNoteName writes a MIDI key in scientific pitch notation using sharps.
func FormatNoteName(key uint8) (string, error) {
	if key > 127 {
		return "", fmt.Errorf("sequencer: key %d is outside the MIDI range", key)
	}
	return keyNames[key%12] + strconv.Itoa(int(key)/12-1), nil
}

// KeyToFrequency converts a MIDI key to equal-tempered Hertz at A4 = 440 Hz.
func KeyToFrequency(key uint8) (float64, error) {
	if key > 127 {
		return 0, fmt.Errorf("sequencer: key %d is outside the MIDI range", key)
	}
	return 440 * math.Exp2(float64(int(key)-69)/12), nil
}
