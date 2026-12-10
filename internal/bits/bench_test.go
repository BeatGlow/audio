package bits_test

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio/internal/bits"
)

var sink uint64

// BenchmarkRead reads fixed-width fields back to back over a 64 KiB buffer,
// byte aligned (the field width is a multiple of 8) or unaligned (a 3-bit
// prefix field offsets every later read).
func BenchmarkRead(b *testing.B) {
	data := testData(64 << 10)
	for _, width := range []int{1, 3, 5, 8, 12, 16, 24, 32} {
		for _, aligned := range []bool{true, false} {
			if aligned && width%8 != 0 {
				continue
			}
			name := fmt.Sprintf("w%d/unaligned", width)
			if aligned {
				name = fmt.Sprintf("w%d/aligned", width)
			}
			b.Run(name, func(b *testing.B) {
				var total uint64
				r := bits.New(data)
				b.SetBytes(int64(width))
				for b.Loop() {
					if r.Remaining() < width {
						r.Reset(data)
						if !aligned {
							r.Skip(3)
						}
					}
					total += uint64(r.Read(width))
				}
				sink = total
			})
		}
	}
}

func BenchmarkRead64(b *testing.B) {
	data := testData(64 << 10)
	for _, width := range []int{33, 48, 64} {
		b.Run(fmt.Sprintf("w%d", width), func(b *testing.B) {
			var total uint64
			r := bits.New(data)
			r.Skip(3)
			b.SetBytes(int64(width))
			for b.Loop() {
				if r.Remaining() < width {
					r.Reset(data)
					r.Skip(3)
				}
				total += r.Read64(width)
			}
			sink = total
		})
	}
}
