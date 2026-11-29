//go:build (!darwin && !linux) || (!amd64 && !arm64)

package codec

func loadDSDLibrary(_, _, _ string, _ []dsdSymbol) error {
	return ErrDSDLibraryUnavailable
}

func dsdNativeCallback(any) uintptr { return 0 }
