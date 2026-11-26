//go:build !linux || (!arm64 && !amd64)

package audio

import "errors"

func openTapPCM() (tapPCM, error) {
	return nil, errors.ErrUnsupported
}
