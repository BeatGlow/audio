package golden_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// buildCLI builds the ba command with the build tags of this test.
func buildCLI(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "ba")
	args := []string{"build", "-buildvcs=false", "-o", binary}
	if strings.HasSuffix(buildSuffix, "purego") {
		args = append(args, "-tags=purego")
	}
	cmd := exec.Command("go", append(args, "./cmd/ba")...)
	cmd.Dir = repositoryRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build ba: %v\n%s", err, out)
	}
	return binary
}

func runCLI(t *testing.T, r *record, key, binary, dir string, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	r.set(key+".exit", code)
	// Error text changes with package names, so only the exit code and the
	// presence of a message are pinned.
	r.set(key+".stderr", stderr.Len() != 0)
	i := 0
	for line := range strings.Lines(stdout.String()) {
		r.set(fmt.Sprintf("%s.stdout%03d", key, i), strings.TrimRight(line, "\n"))
		i++
	}
}

// inputName is the file name a fixture has once its storage encoding is gone.
func (f fixture) inputName() string {
	name := filepath.Base(f.path)
	switch f.kind {
	case base64Fixture:
		return strings.TrimSuffix(name, ".b64") + ".ape"
	case gzipFixture:
		return strings.TrimSuffix(name, ".gz")
	}
	return name
}

// TestCLIInfo records what ba info prints for every fixture.
func TestCLIInfo(t *testing.T) {
	skipUnderRace(t)
	fixtures, _ := inventory(t)
	binary := buildCLI(t)
	t.Run("all", func(t *testing.T) {
		for _, f := range fixtures {
			t.Run(f.path, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				name := f.inputName()
				if err := os.WriteFile(filepath.Join(dir, name), f.content(t), 0o600); err != nil {
					t.Fatal(err)
				}
				r := newRecord()
				runCLI(t, r, "text", binary, dir, "info", name)
				runCLI(t, r, "json", binary, dir, "info", "--json", name)
				check(t, "cli/"+strings.TrimPrefix(f.recordName(), "fixtures/"), r)
			})
		}
	})
	for _, command := range []string{"info", "play", "transcode"} {
		t.Run(command+"-help", func(t *testing.T) {
			r := newRecord()
			runCLI(t, r, "help", binary, t.TempDir(), command, "--help")
			check(t, "cli/"+command+"-help", r)
		})
	}
	if !t.Failed() && !filtered() {
		checkStrayRecords(t, "cli")
	}
}
