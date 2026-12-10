package synth

import (
	"errors"
	"fmt"
	"strings"

	"github.com/BeatGlow/audio/synth/midi"
)

// ErrInvalid reports an invalid configuration, argument, voice control or
// MIDI message.
var ErrInvalid = errors.New("synth: invalid argument")

// markedError has its own message and also matches a sentinel.
type markedError struct {
	err      error
	sentinel error
}

func (e *markedError) Error() string   { return e.err.Error() }
func (e *markedError) Unwrap() []error { return []error{e.err, e.sentinel} }

// invalidf formats like fmt.Errorf with the "synth: " prefix and returns an
// error that also matches ErrInvalid.
func invalidf(format string, args ...any) error {
	return &markedError{err: fmt.Errorf("synth: "+format, args...), sentinel: ErrInvalid}
}

// unsupportedf formats like fmt.Errorf with the "synth: " prefix and returns
// an error that also matches errors.ErrUnsupported.
func unsupportedf(format string, args ...any) error {
	return &markedError{err: fmt.Errorf("synth: "+format, args...), sentinel: errors.ErrUnsupported}
}

// wrappedError adds context to an error and keeps it in the chain.
type wrappedError struct {
	msg string
	err error
}

func (e *wrappedError) Error() string { return e.msg }
func (e *wrappedError) Unwrap() error { return e.err }

// wrapf returns "synth: <context>: <detail>", where the context is formatted
// like fmt.Sprintf and the detail is the message of err without its own
// "synth: " prefix, so that nested errors carry the prefix once.
func wrapf(err error, format string, args ...any) error {
	detail := strings.TrimPrefix(err.Error(), "synth: ")
	return &wrappedError{msg: "synth: " + fmt.Sprintf(format, args...) + ": " + detail, err: err}
}

var errRootHz = invalidf("PCM instrument root frequency must be finite and positive")

// invalidMessage reports a MIDI message that the synth cannot schedule.
func invalidMessage(m midi.Message) error {
	return invalidf("invalid MIDI message %#02x %#02x %#02x", m.Status, m.Data1, m.Data2)
}

// validateSysEx checks a complete system exclusive message.
func validateSysEx(data []byte) error {
	if !midi.ValidSysEx(data) {
		return errSysEx
	}
	return nil
}

var errSysEx = invalidf("system exclusive message must run from 0xF0 to 0xF7 with 7-bit data")
