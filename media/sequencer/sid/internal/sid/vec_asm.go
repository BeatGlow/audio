//go:build !purego && (amd64 || arm64)

package sid

// NEON and SSE2 are part of the arm64 and amd64 baselines.
const haveVec = true

// The Vec functions below process n samples, a multiple of 8, from the
// accumulator state a (masked to 24 bits). They are implemented in
// vec_arm64.s and vec_amd64.s and give the same samples as the Go generators.

//go:noescape
func genSawtoothVec(dst *uint16, n int, a, f uint32)

//go:noescape
func genTriangleVec(dst *uint16, n int, a, f, r, rf uint32)

//go:noescape
func genPulseVec(dst *uint16, n int, a, f, pw uint32)

// mixVec is [LinearMixer.MixBlock] for n samples, a multiple of 8.
//
//go:noescape
func mixVec(out *int32, w0, w1, w2 *uint16, e0, e1, e2 *uint8, n int, vol uint32)

// fill8Vec and fill16Vec store x to n bytes or n words, a multiple of 32 and
// 16.
//
//go:noescape
func fill8Vec(dst *uint8, n int, x uint8)

//go:noescape
func fill16Vec(dst *uint16, n int, x uint16)
