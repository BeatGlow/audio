package codec

import "errors"

// ErrDSDLibraryUnavailable is retained for compatibility with earlier
// versions that needed an optional native DSD decoder library.
var ErrDSDLibraryUnavailable = errors.New("codec: optional DSD decoder library unavailable")
