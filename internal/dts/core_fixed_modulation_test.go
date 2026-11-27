package dts

import "testing"

func TestCoreModulationRoundsOddDotBeforeReflection(t *testing.T) {
	// This synthetic impulse makes the odd dot land exactly halfway.
	// The modulation integers were recovered from the bit-exact FFmpeg
	// PCM using the Annex D.8 non-perfect reconstruction window.
	input := [coreSubbands]int32{
		0, 0, 0, -207, 207, 0, 0, -1043,
		1043, 0, 0, -1043, 1043, 0, 0, -1043,
		1043, 0, 0, -1043, 1043, 0, 0, -1043,
		1043, 0, 0, -1043, 1043, 0, 0, -1043,
	}
	want := [coreSubbands]int32{
		-63, -46, -17, 16, 43, 56, 48, 20,
		-23, -69, -103, -105, -53, 86, 410, 1769,
		-1858, -475, -110, 75, 166, 181, 137, 51,
		-52, -145, -201, -191, -91, 139, 625, 2567,
	}
	var got [coreSubbands]int32
	modulateCoreFixed(&input, &got)
	for i, sample := range got {
		if sample != want[i] {
			t.Errorf("phase %d = %d, want %d", i, sample, want[i])
		}
	}
}
