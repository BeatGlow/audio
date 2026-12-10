package dolby

import (
	"errors"
	"testing"
)

func TestErrUnsupportedWrapsStandardError(t *testing.T) {
	standard := errors.ErrUnsupported
	if !errors.Is(ErrUnsupported, standard) {
		t.Error("errors.Is(ErrUnsupported, errors.ErrUnsupported) = false, want true")
	}
	// The reversed order is intended: the bare error must not match.
	if errors.Is(standard, ErrUnsupported) { //nolint:staticcheck
		t.Error("errors.Is(errors.ErrUnsupported, ErrUnsupported) = true, want false")
	}
}
