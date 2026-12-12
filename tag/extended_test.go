package tag_test

import (
	"testing"

	"github.com/BeatGlow/audio/tag"
)

func single(key tag.Key, value string) tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{{Key: key, Values: []string{value}}}, nil)
}

// Our own choice: BPM is a positive decimal, anything else is 0.
func TestBPM(t *testing.T) {
	for _, c := range []struct {
		in   string
		want float64
	}{
		{"120", 120}, {"120.5", 120.5}, {" 98 ", 98}, {"", 0}, {"abc", 0}, {"-3", 0},
		{"0", 0}, {"NaN", 0}, {"Inf", 0},
	} {
		if got := single(tag.BPM, c.in).BPM(); got != c.want {
			t.Errorf("BPM(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := (tag.Metadata{}).BPM(); got != 0 {
		t.Errorf("BPM without a tag = %v", got)
	}
}

// Our own choice: any value except empty, "0", "false" and "no" is true. The
// iTunes TCMP frame and the Vorbis COMPILATION field use "1".
func TestCompilation(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"1", true}, {"0", false}, {"true", true}, {"True", true}, {"false", false},
		{"no", false}, {"", false}, {" 1 ", true},
	} {
		if got := single(tag.Compilation, c.in).Compilation(); got != c.want {
			t.Errorf("Compilation(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
