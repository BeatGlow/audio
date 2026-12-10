package wavpack_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/dsd"
	"github.com/BeatGlow/audio/tag"
)

func load(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readAll(t testing.TB, r audio.Source[float64], chunk int) [][]float64 {
	t.Helper()
	n := len(r.PCMFormat().Layout)
	out := make([][]float64, n)
	buf := make(audio.Buffer[float64], n)
	for i := range buf {
		buf[i] = make([]float64, chunk)
	}
	for {
		got, err := r.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:got]...)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("read: %v", err)
			}
			return out
		}
	}
}

// TestLeadingTag checks that an ID3v2 tag in front of the file works when
// only the wavpack container and the dsd codec are imported.
func TestLeadingTag(t *testing.T) {
	data := load(t, "stereo-dsd.wv")
	meta := tag.NewMetadata([]tag.SourceTag{{Namespace: "id3", Name: "TIT2", Values: []string{"T"}, Key: tag.Title}}, nil)
	id3, err := tagdata.EncodeID3(context.Background(), meta, false)
	if err != nil {
		t.Fatal(err)
	}
	a, err := media.NewReader[float64](context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b, err := media.NewReader[float64](context.Background(), bytes.NewReader(append(id3, data...)))
	if err != nil {
		t.Fatal(err)
	}
	pa, pb := readAll(t, a, 500), readAll(t, b, 500)
	for ch := range pa {
		if !reflect.DeepEqual(pa[ch], pb[ch]) {
			t.Fatal("PCM differs with a leading tag")
		}
	}
	if b.(interface{ Metadata() tag.Metadata }).Metadata().Title() != "T" {
		t.Fatal("leading tag not read")
	}
	_ = a.Close()
	_ = b.Close()
}
