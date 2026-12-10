// Package window generates window functions.
//
// [Hann], [Hamming] and [Blackman] construct symmetric windows, for example for
// filter design. [PeriodicHann] and [PeriodicHamming] construct periodic windows
// for spectrum analysis, and [Rectangular] weights every sample equally.
// [Window.Apply] multiplies a sample slice by its window weights in place.
package window

import (
	"math"
)

const (
	minBlockSize = 4
	tau          = math.Pi * 2
	twoTau       = math.Pi * 4
)

// GeneratorFunc is a type of function that generates a Window based on an input size.
type GeneratorFunc func(int) Window

// Generate calls the GeneratorFunc itself, with the input int `size`.
func (w GeneratorFunc) Generate(size int) Window {
	return w(size)
}

// Window is a custom type for a slice of float64, that represents a Window that shapes
// input signal.
type Window []float64

// Apply will go through the input slice of float64 values, and apply the window to it by
// multiplying the value by the ratio in the respective element in the Window.
func (w Window) Apply(value []float64) {
	for idx := range value {
		value[idx] *= w[idx]
	}
}

//nolint:gochecknoglobals // immutable slice that contains supported block sizes
var blockSizes = []int{8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192}

// New creates a Window from w for the largest supported size that does not
// exceed size. The supported sizes are the powers of two from 8 to 8192, and a
// size below 8 gives 8. New panics if size is 16384 or more.
func New(w GeneratorFunc, size int) Window {
	var (
		count     int
		blockSize = size >> minBlockSize
	)

	for i := blockSize; i > 0; i >>= 1 {
		count++
	}

	return w(blockSizes[count])
}
