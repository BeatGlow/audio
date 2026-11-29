package cpu_test

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	hardware "golang.org/x/sys/cpu"

	"github.com/BeatGlow/audio/internal/cpu"
)

// Each child starts with its own environment so the test covers the feature
// switches that actually govern codec dispatch at startup.
func TestSIMDDisableControlsCodecDispatch(t *testing.T) {
	const child = "BEATGLOW_TEST_CPU_FEATURES"
	if os.Getenv(child) == "1" {
		fmt.Printf(
			"features: %t %t %t %t\n",
			cpu.HasAVX2(),
			cpu.HasSSSE3(),
			cpu.HasNEON(),
			cpu.HasCRC16Fold(),
		)
		return
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	x86CRC := hardware.X86.HasPCLMULQDQ && hardware.X86.HasSSSE3 && hardware.X86.HasSSE41
	armCRC := hardware.ARM64.HasPMULL
	for _, tc := range []struct {
		name, value              string
		avx2, ssse3, neon, crc16 bool
	}{
		{
			"unknown tokens keep detected features",
			"unknown,",
			hardware.X86.HasAVX2,
			hardware.X86.HasSSSE3,
			hardware.ARM64.HasASIMD,
			x86CRC || armCRC,
		},
		{
			"disable AVX without disabling SSSE3 or CRC",
			" AVX ",
			false,
			hardware.X86.HasSSSE3,
			hardware.ARM64.HasASIMD,
			x86CRC || armCRC,
		},
		{
			"disable SSSE3 and higher tiers",
			"ssse3",
			false,
			false,
			hardware.ARM64.HasASIMD,
			armCRC,
		},
		{
			"disable NEON including PMULL",
			"neon",
			hardware.X86.HasAVX2,
			hardware.X86.HasSSSE3,
			false,
			x86CRC,
		},
		{
			"select features in a list",
			"sse41, NeOn",
			false,
			hardware.X86.HasSSSE3,
			false,
			false,
		},
		{
			"disable x86 CRC without disabling other kernels",
			"pclmulqdq",
			hardware.X86.HasAVX2,
			hardware.X86.HasSSSE3,
			hardware.ARM64.HasASIMD,
			armCRC,
		},
		{
			"disable ARM CRC without disabling NEON",
			"pmull",
			hardware.X86.HasAVX2,
			hardware.X86.HasSSSE3,
			hardware.ARM64.HasASIMD,
			x86CRC,
		},
		{
			"disable every codec kernel",
			"all",
			false,
			false,
			false,
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// #nosec G204 -- binary is this test executable.
			cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestSIMDDisableControlsCodecDispatch$")
			cmd.Env = append(os.Environ(), child+"=1", "SIMD_DISABLE="+tc.value)
			output, err := cmd.CombinedOutput()
			want := fmt.Sprintf("features: %t %t %t %t\n", tc.avx2, tc.ssse3, tc.neon, tc.crc16)
			if err != nil || !strings.HasPrefix(string(output), want) {
				t.Fatalf("SIMD_DISABLE=%q: output %q, want prefix %q, error %v", tc.value, output, want, err)
			}
		})
	}
}
