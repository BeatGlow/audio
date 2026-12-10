package golden_test

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var updating = flag.Bool("update", false, "rewrite the golden records")

const (
	recordDir        = "testdata/golden"
	referenceVariant = "arm64"
	// statsTolerance is the largest accepted absolute difference, in full
	// scale units, between two floating point PCM summary values.
	statsTolerance = 2e-6
	absent         = "<absent>"
)

var variant = runtime.GOARCH + buildSuffix + cpuSuffix()

// skipUnderRace skips the golden cases in race builds. They compare output,
// which the race detector slows down by a factor of about twenty and whose
// floating point rounding it changes.
func skipUnderRace(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("golden records are compared without -race: run go test ./internal/test/golden/...")
	}
}

// record is an ordered list of "key = value" lines.
type record struct {
	keys   []string
	values map[string]string
}

func newRecord() *record { return &record{values: map[string]string{}} }

// set stores one value. Values must fit on one line.
func (r *record) set(key string, value any) {
	text := fmt.Sprint(value)
	if strings.ContainsAny(text, "\r\n") {
		text = strconv.Quote(text)
	}
	if _, ok := r.values[key]; ok {
		panic("golden: duplicate key " + key)
	}
	r.keys = append(r.keys, key)
	r.values[key] = text
}

func (r *record) encode() string {
	var b strings.Builder
	for _, key := range r.keys {
		fmt.Fprintf(&b, "%s = %s\n", key, r.values[key])
	}
	return b.String()
}

func readRecord(path string) (*record, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r := newRecord()
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, " = ")
		if !ok {
			return nil, fmt.Errorf("%s: malformed line %q", path, line)
		}
		r.set(key, value)
	}
	return r, nil
}

var checked sync.Map // record names produced by this run

// check compares got with the golden record called name, or writes it when
// -update is set.
func check(t *testing.T, name string, got *record) {
	t.Helper()
	checked.Store(name, true)
	basePath := filepath.Join(recordDir, filepath.FromSlash(name)+".txt")
	overridePath := filepath.Join(recordDir, "variants", variant, filepath.FromSlash(name)+".txt")
	if *updating {
		if variant == referenceVariant {
			writeRecord(t, basePath, got.encode())
			return
		}
		base, err := readRecord(basePath)
		if err != nil {
			t.Fatalf("update %s first: %v", referenceVariant, err)
		}
		diff := newRecord()
		for _, key := range got.keys {
			want, ok := base.values[key]
			if !ok || !sameValue(key, want, got.values[key]) {
				diff.set(key, got.values[key])
			}
		}
		for _, key := range base.keys {
			if _, ok := got.values[key]; !ok {
				diff.set(key, absent)
			}
		}
		if len(diff.keys) == 0 {
			if err := os.Remove(overridePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			return
		}
		writeRecord(t, overridePath, diff.encode())
		return
	}

	want, err := readRecord(basePath)
	if err != nil {
		t.Fatalf("golden record %s: %v (run with -update on %s to create it)", name, err, referenceVariant)
	}
	override, err := readRecord(overridePath)
	switch {
	case errors.Is(err, fs.ErrNotExist) || variant == referenceVariant:
	case err != nil:
		t.Fatal(err)
	default:
		for _, key := range override.keys {
			value := override.values[key]
			if value == absent {
				delete(want.values, key)
				want.keys = slices.DeleteFunc(want.keys, func(k string) bool { return k == key })
			} else if _, ok := want.values[key]; ok {
				want.values[key] = value
			} else {
				want.set(key, value)
			}
		}
	}
	var failures []string
	for _, key := range want.keys {
		actual, ok := got.values[key]
		switch {
		case !ok:
			failures = append(failures, fmt.Sprintf("missing %s = %s", key, want.values[key]))
		case !sameValue(key, want.values[key], actual):
			failures = append(failures, fmt.Sprintf("%s\n    want %s\n    got  %s", key, want.values[key], actual))
		}
	}
	for _, key := range got.keys {
		if _, ok := want.values[key]; !ok {
			failures = append(failures, fmt.Sprintf("unrecorded %s = %s", key, got.values[key]))
		}
	}
	if len(failures) != 0 {
		const limit = 20
		total := len(failures)
		if total > limit {
			failures = failures[:limit]
		}
		t.Errorf("%s (%s): %d differences\n  %s", name, variant, total, strings.Join(failures, "\n  "))
	}
}

func writeRecord(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sameValue(key, want, got string) bool {
	if want == got {
		return true
	}
	if !strings.HasSuffix(key, ".stats") {
		return false
	}
	a, b := strings.Fields(want), strings.Fields(got)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, errX := strconv.ParseFloat(a[i], 64)
		y, errY := strconv.ParseFloat(b[i], 64)
		if errX != nil || errY != nil {
			if a[i] != b[i] {
				return false
			}
			continue
		}
		if math.Abs(x-y) > statsTolerance {
			return false
		}
	}
	return true
}

// checkStrayRecords reports record files below dir that no case produced.
func checkStrayRecords(t *testing.T, dir string) {
	t.Helper()
	roots := []string{recordDir}
	entries, err := os.ReadDir(filepath.Join(recordDir, "variants"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, entry := range entries {
		roots = append(roots, filepath.Join(recordDir, "variants", entry.Name()))
	}
	for _, root := range roots {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			name := strings.TrimSuffix(filepath.ToSlash(relative), ".txt")
			if _, ok := checked.Load(name); !ok {
				t.Errorf("stray golden record %s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
