package fourier

import (
	"sync"
	"testing"
)

func TestFFTConcurrentTransforms(t *testing.T) {
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, size := range []int{2048, 4096, 4096, 8192, 1024} {
		workers.Go(func() {
			input := make([]complex128, size)
			input[0] = 1
			<-start
			spectrum := FFT(input)
			if len(spectrum) != size {
				t.Errorf("FFT of %d samples returned %d bins", size, len(spectrum))
				return
			}
			for i, bin := range spectrum {
				if bin != 1 {
					t.Errorf("FFT of %d samples, bin %d = %v, want 1", size, i, bin)
					return
				}
			}
		})
	}
	close(start)
	workers.Wait()
}
