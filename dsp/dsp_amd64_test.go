//go:build amd64 && !purego

package dsp_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/cpu"

	"github.com/BeatGlow/audio/dsp"
	"github.com/BeatGlow/audio/dsp/window"
)

// TestAMD64SIMDMatchesScalar exercises the same public spectrum and resampling
// APIs on both backends in separate processes so dispatch stays immutable.
func TestAMD64SIMDMatchesScalar(t *testing.T) {
	const scalarChild = "BEATGLOW_DSP_SCALAR_CHILD"
	if os.Getenv(scalarChild) == "1" {
		if cpu.X86.HasAVX || cpu.X86.HasFMA {
			t.Fatal("CPU feature masking did not select the scalar path")
		}
		writeParityResults(t)
		os.Exit(0)
	}
	const noFMAChild = "BEATGLOW_DSP_NO_FMA_CHILD"
	if os.Getenv(noFMAChild) == "1" {
		if !cpu.X86.HasAVX || cpu.X86.HasFMA {
			t.Fatal("CPU feature masking did not select AVX with scalar FIR")
		}
		writeParityResults(t)
		os.Exit(0)
	}
	if !cpu.X86.HasAVX {
		t.Skip("AVX is unavailable")
	}
	got := amd64ParityResults(t)
	compareParityResults(t, got, runParityChild(t, scalarChild, "cpu.avx=off,cpu.fma=off"), "scalar")
	if cpu.X86.HasFMA {
		compareParityResults(t, got, runParityChild(t, noFMAChild, "cpu.fma=off"), "AVX with scalar FIR")
	} else {
		t.Log("FMA is unavailable; the decimator is using its scalar fallback")
	}
}

func writeParityResults(t *testing.T) {
	t.Helper()
	if err := binary.Write(os.Stdout, binary.LittleEndian, amd64ParityResults(t)); err != nil {
		t.Fatal(err)
	}
}

func runParityChild(t *testing.T, childMode, goDebug string) []float32 {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAMD64SIMDMatchesScalar$")
	cmd.Env = append(os.Environ(), childMode+"=1", "GODEBUG="+goDebug)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("run %s backend: %v, output %q", childMode, err, output)
	}
	if len(output)%4 != 0 {
		t.Fatalf("%s backend wrote %d bytes, not a sequence of float32 values", childMode, len(output))
	}
	want := make([]float32, len(output)/4)
	if err := binary.Read(bytes.NewReader(output), binary.LittleEndian, want); err != nil {
		t.Fatal(err)
	}
	return want
}

func compareParityResults(t *testing.T, got, want []float32, backend string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s backend produced %d values, SIMD produced %d", backend, len(want), len(got))
	}
	for i, value := range got {
		if diff := math.Abs(float64(value) - float64(want[i])); !(diff <= 2e-6) {
			t.Fatalf("result %d SIMD = %.9g, %s = %.9g (difference %.9g)", i, value, backend, want[i], diff)
		}
	}
}

func amd64ParityResults(t *testing.T) []float32 {
	t.Helper()
	random := rand.New(rand.NewPCG(31415, 27183))
	src := make([]dsp.Stereo, 4096)
	for i := range src {
		src[i] = dsp.Stereo{random.Float32()*2 - 1, random.Float32()*2 - 1}
	}
	var output []float32
	for _, size := range []int{8, 16, 2048, 4096} {
		analyzer, err := dsp.NewSpectrumAnalyzer(size, window.PeriodicHann)
		if err != nil {
			t.Fatal(err)
		}
		left, right := make([]float32, size/2+1), make([]float32, size/2+1)
		analyzer.Spectrum(left, right, src[:size])
		output = append(output, left...)
		output = append(output, right...)
	}
	for _, rate := range []int{44100, 45000, 46000} {
		d, err := dsp.NewDecimator(dsp.DecimationProfile{
			InputHz:    48000,
			OutputHz:   rate,
			PassbandHz: 20000,
		})
		if err != nil {
			t.Fatal(err)
		}
		dst := make([]dsp.Stereo, len(src))
		dst = dst[:d.Process(dst, src)]
		for _, sample := range dst {
			output = append(output, sample[:]...)
		}
	}
	return output
}
