package silk

import "errors"

var (
	errUnsupportedSilkFrameDuration = errors.New("unsupported silk frame duration")
	errOutBufferTooSmall            = errors.New("out isn't large enough")
)
