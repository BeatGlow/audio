package window

// Rectangular returns an n-point rectangular window. Every coefficient is 1.
func Rectangular(n int) Window {
	r := make(Window, n)
	for i := range r {
		r[i] = 1
	}
	return r
}
