package celt

import "errors"

var (
	errInvalidFrameSize    = errors.New("invalid CELT frame size")
	errInvalidBand         = errors.New("invalid CELT band")
	errInvalidSampleRate   = errors.New("invalid CELT sample rate")
	errInvalidChannelCount = errors.New("invalid CELT channel count")
	errRangeCoderSymbol    = errors.New("invalid CELT range coder symbol")
)
