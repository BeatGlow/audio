package asf

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type object struct {
	data   []byte
	packet int64
	index  int
}

func readAll(t *testing.T, r *packetReader) []object {
	t.Helper()
	var out []object
	for {
		data, err := r.Next(context.Background())
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		packet, index := r.Origin()
		out = append(out, object{slices.Clone(data), packet, index})
	}
}

// TestResume opens the packets at the origin of every object and checks that
// the objects that follow, from the one it names, are the same ones.
func TestResume(t *testing.T) {
	files, _ := filepath.Glob("../../../testdata/wma-*.wma")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	resumed := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(filepath.Base(file), func(t *testing.T) {
			src := bytes.NewReader(data)
			h, err := readHeader(src, src.Size(), false)
			if err != nil || h.StreamNumber == 0 {
				t.Skip("no stream")
			}
			first, err := openPacketsAt(src, src.Size(), h, 0)
			if err != nil {
				t.Skip(err)
			}
			all := readAll(t, first)
			for k, want := range all {
				r, err := openPacketsAt(src, src.Size(), h, want.packet)
				if err != nil {
					t.Fatal(err)
				}
				for range want.index {
					if _, err := r.Next(context.Background()); err != nil {
						t.Fatalf("object %d: dropping: %v", k, err)
					}
				}
				got := readAll(t, r)
				if len(got) == 0 || !bytes.Equal(got[0].data, want.data) || got[0].packet != want.packet || got[0].index != want.index {
					t.Fatalf("object %d resumed at %d/%d is not the same object", k, want.packet, want.index)
				}
				if !slices.EqualFunc(got[1:], all[k+1:], func(a, b object) bool { return bytes.Equal(a.data, b.data) }) {
					t.Fatalf("object %d: the objects after it differ", k)
				}
				resumed++
			}
		})
	}
	t.Logf("%d resumes", resumed)
}
