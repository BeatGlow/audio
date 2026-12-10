package flac

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

// referenceLPC restores an LPC subframe as RFC 9639 section 9.2.6 states it
// and then restores the wasted bits. ok is false when a sample leaves the
// signed width-bit range.
func referenceLPC(residual []int64, coefficients []int64, shift, width, wasted uint) (out []int64, ok bool) {
	out = slices.Clone(residual)
	order := len(coefficients)
	limit := int64(1) << (width - 1)
	for i := order; i < len(out); i++ {
		var prediction int64
		for j, c := range coefficients {
			prediction += c * out[i-1-j]
		}
		out[i] += prediction >> shift
		if out[i] < -limit || out[i] >= limit {
			return nil, false
		}
	}
	for i := range out {
		out[i] <<= wasted
	}
	return out, true
}

// lpcCase builds a contractive predictor: the lead tap is one half and the
// other taps sum to at most one quarter in magnitude. Every sample then stays
// within four times the largest residual, inside the width, so the restore
// succeeds.
func lpcCase(rng *rand.Rand, order int, width uint) (residual, coefficients []int64, shift uint) {
	shift = 2 + uint(rng.IntN(14))
	coefficients = make([]int64, order)
	coefficients[0] = 1 << (shift - 1)
	tap := int64(1) << (shift - 2) / int64(order)
	for j := 1; j < order; j++ {
		coefficients[j] = rng.Int64N(2*tap+1) - tap
	}
	residual = make([]int64, 512)
	span := int64(1) << (width - 3)
	for i := range residual {
		residual[i] = rng.Int64N(span) - span/2
	}
	return residual, coefficients, shift
}

func TestRestoreLPCOrderMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for order := 1; order <= 12; order++ {
		for _, width := range []uint{8, 16, 24, 32, 33} {
			for _, wasted := range []uint{0, 1, 8} {
				if width+wasted > 33 {
					continue
				}
				for range 20 {
					residual, coefficients, shift := lpcCase(rng, order, width)
					want, ok := referenceLPC(residual, coefficients, shift, width, wasted)
					if !ok {
						t.Fatalf("order %d width %d: test predictor left the range", order, width)
					}

					got64 := slices.Clone(residual)
					handled, err := restoreLPCOrder(got64, coefficients, shift, width, wasted)
					if !handled {
						t.Fatalf("order %d not handled", order)
					}
					checkLPCResult(t, order, width, wasted, ok, err, got64, want)

					if width+wasted <= 32 {
						got32 := make([]int32, len(residual))
						for i, r := range residual {
							got32[i] = int32(r)
						}
						_, err := restoreLPCOrder(got32, coefficients, shift, width, wasted)
						wide := make([]int64, len(got32))
						for i, s := range got32 {
							wide[i] = int64(s)
						}
						checkLPCResult(t, order, width, wasted, ok, err, wide, want)
					}
				}
			}
		}
	}
}

func checkLPCResult(t *testing.T, order int, width, wasted uint, ok bool, err error, got, want []int64) {
	t.Helper()
	if !ok {
		if !errors.Is(err, ErrSampleOutOfRange) {
			t.Fatalf("order %d width %d wasted %d: err %v, want ErrSampleOutOfRange", order, width, wasted, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("order %d width %d wasted %d: %v", order, width, wasted, err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order %d width %d wasted %d: samples differ from RFC 9639 reference", order, width, wasted)
	}
}

func TestRestoreLPCOrderReportsOutOfRange(t *testing.T) {
	// Order 1 with a unit tap integrates the residual, so a constant
	// residual of 100 leaves the 8-bit range after two samples.
	samples := []int32{0, 100, 100, 100}
	handled, err := restoreLPCOrder(samples, []int64{1}, 0, 8, 0)
	if !handled || !errors.Is(err, ErrSampleOutOfRange) {
		t.Fatalf("handled %v, err %v, want ErrSampleOutOfRange", handled, err)
	}
}

func TestRestoreLPCOrderDeclinesHighOrders(t *testing.T) {
	samples := make([]int32, 64)
	if handled, _ := restoreLPCOrder(samples, make([]int64, 13), 0, 16, 0); handled {
		t.Fatal("order 13 handled, want the generic restore")
	}
}
