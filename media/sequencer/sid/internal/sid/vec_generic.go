//go:build purego || (!amd64 && !arm64)

package sid

const haveVec = false

func genSawtoothVec(dst *uint16, n int, a, f uint32)                              {}
func genTriangleVec(dst *uint16, n int, a, f, r, rf uint32)                       {}
func genPulseVec(dst *uint16, n int, a, f, pw uint32)                             {}
func mixVec(out *int32, w0, w1, w2 *uint16, e0, e1, e2 *uint8, n int, vol uint32) {}
func fill8Vec(dst *uint8, n int, x uint8)                                         {}
func fill16Vec(dst *uint16, n int, x uint16)                                      {}
