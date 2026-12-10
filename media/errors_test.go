package media_test

import (
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// Format packages build their errors with these helpers, so the message must
// stay the plain formatted text and the cause must stay reachable.
func TestMarkedErrors(t *testing.T) {
	cause := io.ErrUnexpectedEOF
	un := media.Unsupportedf("x: %d channels: %w", 9, cause)
	if un.Error() != "x: 9 channels: unexpected EOF" || !errors.Is(un, media.ErrUnsupported) || !errors.Is(un, cause) || errors.Is(un, media.ErrCorrupt) {
		t.Errorf("Unsupportedf = %v", un)
	}
	co := media.Corruptf("x: bad CRC")
	if co.Error() != "x: bad CRC" || !errors.Is(co, media.ErrCorrupt) || errors.Is(co, media.ErrUnsupported) {
		t.Errorf("Corruptf = %v", co)
	}
}
