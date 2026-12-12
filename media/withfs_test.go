package media_test

import (
	"errors"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio/media"
)

// readAtFS hides Seek from the files of a MapFS, as a network share may.
type readAtFS struct{ fstest.MapFS }

type readAtFile struct {
	fs.File
	io.ReaderAt
}

func (f readAtFS) Open(name string) (fs.File, error) {
	file, err := f.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	return readAtFile{file, file.(io.ReaderAt)}, nil
}

func TestReaderWithFS(t *testing.T) {
	files := fstest.MapFS{
		"Artist/Album/a.wv":  {Data: []byte("input")},
		"Artist/Album/a.wvc": {Data: []byte("correction")},
		"Artist/Album/cd/b":  {Data: []byte("nested")},
	}
	for name, fsys := range map[string]fs.FS{"seeker": files, "reader at": readAtFS{files}} {
		t.Run(name, func(t *testing.T) {
			s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
			_ = mustReader[int16](t, newRDScenario(s), media.WithFS(fsys, "Artist/Album/a.wv"))
			if s.opts.Name != "a.wv" || s.opts.OpenFile == nil {
				t.Fatalf("options = %+v", s.opts)
			}
			for sibling, want := range map[string]string{"a.wvc": "correction", "cd/b": "nested"} {
				rs, err := s.opts.OpenFile(sibling)
				if err != nil {
					t.Fatalf("OpenFile(%q): %v", sibling, err)
				}
				if _, err := rs.Seek(2, io.SeekStart); err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(rs)
				if err != nil || string(data) != want[2:] {
					t.Fatalf("OpenFile(%q) from 2 = %q, %v", sibling, data, err)
				}
				if err := rs.(io.Closer).Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
			}
			if _, err := s.opts.OpenFile("missing.wvc"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("missing sibling: %v", err)
			}
		})
	}

	// A later option replaces the name WithFS set.
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
	_ = mustReader[int16](t, newRDScenario(s), media.WithFS(files, "Artist/Album/a.wv"), media.WithInputName("x.wv"))
	if s.opts.Name != "x.wv" {
		t.Fatalf("name = %q", s.opts.Name)
	}

	for _, bad := range []string{"", ".", "/abs", "a/../b", "a//b"} {
		if _, err := media.NewReader[int16](t.Context(), nil, media.WithFS(files, bad)); err == nil {
			t.Errorf("WithFS(%q) was accepted", bad)
		}
	}
	if _, err := media.NewReader[int16](t.Context(), nil, media.WithFS(nil, "a")); err == nil {
		t.Error("WithFS(nil) was accepted")
	}
}
