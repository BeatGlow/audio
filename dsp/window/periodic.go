package window

import "math"

// PeriodicHann returns an n-point periodic Hann window for spectrum analysis.
// Its coefficients are the first n of an n+1 point symmetric window. A
// one-point window is 1.
func PeriodicHann(n int) Window {
	return periodicCosine(n, 0.5, 0.5)
}

// PeriodicHamming returns an n-point periodic Hamming window for spectrum
// analysis. Its coefficients are the first n of an n+1 point symmetric window.
// A one-point window is 1.
func PeriodicHamming(n int) Window {
	return periodicCosine(n, 0.54, 0.46)
}

func periodicCosine(n int, center, depth float64) Window {
	if n == 1 {
		return Window{1}
	}
	r := make(Window, n)
	for i := range r {
		r[i] = center - depth*math.Cos(tau*float64(i)/float64(n))
	}
	return r
}
