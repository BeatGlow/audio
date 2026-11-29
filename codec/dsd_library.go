package codec

import (
	"errors"
	"sync"
	"sync/atomic"
)

// ErrDSDLibraryUnavailable means a required optional DSD decoder library
// could not be loaded on this platform.
var ErrDSDLibraryUnavailable = errors.New("codec: optional DSD decoder library unavailable")

type dsdSymbol struct {
	name string
	dest any
}

var dsdCallbacks struct {
	next   atomic.Uintptr
	values sync.Map
}

func addDSDCallback(value any) uintptr {
	id := dsdCallbacks.next.Add(1)
	dsdCallbacks.values.Store(id, value)
	return id
}
