//go:build (darwin || linux) && (amd64 || arm64)

package codec

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/ebitengine/purego"
)

func loadDSDLibrary(env, linux, darwin string, symbols []dsdSymbol) error {
	var names []string
	if path := os.Getenv(env); path != "" {
		names = []string{path}
	} else if runtime.GOOS == "darwin" {
		names = []string{darwin, "/opt/homebrew/lib/" + darwin, "/usr/local/lib/" + darwin}
	} else {
		names = []string{linux}
	}
	var loadErr error
	for _, name := range names {
		handle, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			loadErr = err
			continue
		}
		addresses := make([]uintptr, len(symbols))
		for i, symbol := range symbols {
			addresses[i], err = purego.Dlsym(handle, symbol.name)
			if err != nil {
				break
			}
		}
		if err != nil {
			loadErr = errors.Join(err, purego.Dlclose(handle))
			continue
		}
		for i, symbol := range symbols {
			purego.RegisterFunc(symbol.dest, addresses[i])
		}
		return nil
	}
	return fmt.Errorf("%w: %s (%s) or %s: %v", ErrDSDLibraryUnavailable, linux, darwin, env, loadErr)
}

func dsdNativeCallback(fn any) uintptr { return purego.NewCallback(fn) }
