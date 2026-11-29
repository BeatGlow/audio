package alac_test

import (
	"testing"

	"github.com/BeatGlow/audio/internal/alac"
)

func TestRestoreStereoPreservesPCMAtTheEndOfAnOddSizedBlock(t *testing.T) {
	const frames = 19
	cases := []struct{ u, v, wantLeft, wantRight int32 }{
		{
			u:         32767,
			v:         12,
			wantLeft:  -32766,
			wantRight: 32758,
		},
		{
			u:         -32768,
			v:         -12,
			wantLeft:  32765,
			wantRight: -32759,
		},
		{
			u:         100,
			v:         13,
			wantLeft:  104,
			wantRight: 91,
		},
		{
			u:         -100,
			v:         -13,
			wantLeft:  -103,
			wantRight: -90,
		},
		{
			u:         501,
			v:         -433,
			wantLeft:  393,
			wantRight: 826,
		},
		{
			u:         -777,
			v:         833,
			wantLeft:  -568,
			wantRight: -1401,
		},
		{
			u:         0,
			v:         0,
			wantLeft:  0,
			wantRight: 0,
		},
	}
	left, right := make([]int32, frames), make([]int32, frames)
	for i := range left {
		sample := cases[i%len(cases)]
		left[i], right[i] = sample.u, sample.v
	}
	alac.RestoreStereo(left, right, 16, 2, 3, nil, 0)
	for i := range left {
		want := cases[i%len(cases)]
		if left[i] != want.wantLeft || right[i] != want.wantRight {
			t.Fatalf("frame %d = (%d, %d), want (%d, %d)", i, left[i], right[i], want.wantLeft, want.wantRight)
		}
	}
}

func BenchmarkRestoreStereoALAC(b *testing.B) {
	const frames = 4096
	left, right := make([]int32, frames), make([]int32, frames)
	for i := range left {
		left[i], right[i] = int32(i), int32(i)/3
	}
	b.SetBytes(frames * 8)
	b.ReportAllocs()
	for b.Loop() {
		alac.RestoreStereo(left, right, 16, 1, 1, nil, 0)
	}
}
