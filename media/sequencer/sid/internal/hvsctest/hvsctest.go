// Package hvsctest locates the High Voltage SID Collection for tests.
package hvsctest

import (
	"os"
	"testing"
)

// Dir returns the HVSC C64Music tree that BEATGLOW_HVSC_DIR names. It skips
// the test in -short mode, when the variable is unset and when the tree is
// missing; there is no default location.
func Dir(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("HVSC tests skipped in -short mode")
	}
	root := os.Getenv("BEATGLOW_HVSC_DIR")
	if root == "" {
		t.Skip("set BEATGLOW_HVSC_DIR to the HVSC C64Music directory")
	}
	if _, err := os.Stat(root); err != nil {
		t.Skipf("HVSC tree not found: %v", err)
	}
	return root
}
