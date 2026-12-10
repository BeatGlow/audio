package sid

import (
	"math"
	"math/cmplx"
)

var twCache = map[int][]complex128{}

// fft is an in-place radix-2 transform.
func fft(a []complex128) {
	n := len(a)
	tw := twCache[n]
	if tw == nil {
		tw = make([]complex128, n/2)
		for k := range tw {
			tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		}
		twCache[n] = tw
	}
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	for l := 2; l <= n; l <<= 1 {
		h := l / 2
		st := n / l
		for i := 0; i < n; i += l {
			for k := 0; k < h; k++ {
				u, v := a[i+k], a[i+k+h]*tw[k*st]
				a[i+k], a[i+k+h] = u+v, u-v
			}
		}
	}
}

// welch returns the power spectrum (bins 0..n/2) of x[from:to] with
// Hann windows of n points and 50% overlap.
func welch(x []float64, from, to, n int) []float64 {
	win := make([]float64, n)
	for i := range win {
		win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	ps := make([]float64, n/2+1)
	buf := make([]complex128, n)
	cnt := 0
	for s := from; s+n <= to; s += n / 2 {
		var m float64
		for i := 0; i < n; i++ {
			m += x[s+i]
		}
		m /= float64(n)
		for i := 0; i < n; i++ {
			buf[i] = complex((x[s+i]-m)*win[i], 0)
		}
		fft(buf)
		for i := range ps {
			ps[i] += real(buf[i])*real(buf[i]) + imag(buf[i])*imag(buf[i])
		}
		cnt++
	}
	for i := range ps {
		ps[i] /= float64(cnt)
	}
	return ps
}

// bandLevels sums the spectrum over fractional-octave bands (per octave
// bpo bands) between lo and hi Hz, in dB (arbitrary reference). The centre
// frequencies are returned too.
func bandLevels(ps []float64, n int, fs, lo, hi float64, bpo int) (centre, db []float64) {
	step := math.Pow(2, 1/float64(bpo))
	for f := lo; f*step <= hi; f *= step {
		a, b := f/math.Pow(2, 0.5/float64(bpo)), f*math.Pow(2, 0.5/float64(bpo))
		var s float64
		for k := 1; k < len(ps); k++ {
			fk := float64(k) * fs / float64(n)
			if fk >= a && fk < b {
				s += ps[k]
			}
		}
		centre = append(centre, f)
		db = append(db, 10*math.Log10(s+1e-30))
	}
	return
}
