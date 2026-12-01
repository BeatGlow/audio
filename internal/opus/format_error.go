package opus

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
)

// FormatError also classifies unsupported Opus features as an audio format error.
func FormatError(err error) error {
	if errors.Is(err, ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}
