//go:build purego || !arm64

package dsp

func dotF64(x []float64, w []float32) float64 { return dotF64Scalar(x, w) }

func dot2F64(x, y []float64, w, _ []float32) (float64, float64) { return dot2F64Scalar(x, y, w) }
