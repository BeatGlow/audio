package mp3

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"testing"
)

type countAt struct {
	data  []byte
	calls int
}

func (c *countAt) ReadAt(p []byte, off int64) (int, error) {
	c.calls++
	if off >= int64(len(c.data)) {
		return 0, io.EOF
	}
	n := copy(p, c.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func apeBlockBytes(size int, flags uint32) []byte {
	b := make([]byte, 32)
	copy(b, "APETAGEX")
	binary.LittleEndian.PutUint32(b[8:], 2000)
	binary.LittleEndian.PutUint32(b[12:], uint32(size))
	binary.LittleEndian.PutUint32(b[20:], flags)
	return b
}

// TestAudioEnd checks the trailers that end the audio. ID3v1 is 128 bytes that
// start with "TAG". An APEv2 footer is 32 bytes that start with "APETAGEX"
// whose size field counts the items and the footer, and whose flags bit 31
// says that a 32-byte header precedes the items. Lyrics3v2 ends with a 6-digit
// ASCII size, which counts the block from "LYRICSBEGIN" up to the size field
// (Lyrics3 v2.00 specification), and "LYRICS200".
func TestAudioEnd(t *testing.T) {
	audio := bytes.Repeat([]byte{0xaa}, 4000)
	id3 := append([]byte("TAG"), make([]byte, 125)...)
	items := bytes.Repeat([]byte{'x'}, 100)
	apeFooter := append(append([]byte{}, items...), apeBlockBytes(len(items)+32, 0)...)
	apeBoth := append(append(apeBlockBytes(len(items)+32, 1<<31), items...), apeBlockBytes(len(items)+32, 1<<31)...)
	body := bytes.Repeat([]byte{'l'}, 200)
	lyrics := append(append([]byte("LYRICSBEGIN"), body...), fmt.Sprintf("%06d", len("LYRICSBEGIN")+len(body))+"LYRICS200"...)
	for _, tc := range []struct {
		name  string
		tails [][]byte
	}{
		{"none", nil},
		{"id3v1", [][]byte{id3}},
		{"ape footer", [][]byte{apeFooter}},
		{"ape header and footer", [][]byte{apeBoth}},
		{"ape before id3v1", [][]byte{apeBoth, id3}},
		{"lyrics3v2 before id3v1", [][]byte{lyrics, id3}},
		{"ape after lyrics3v2", [][]byte{lyrics, apeFooter, id3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := append([]byte{}, audio...)
			for _, b := range tc.tails {
				data = append(data, b...)
			}
			src := &countAt{data: data}
			if got := audioEnd(src, int64(len(data)), 0); got != int64(len(audio)) {
				t.Errorf("audio ends at %d, want %d", got, len(audio))
			}
			if src.calls != 1 {
				t.Errorf("%d reads, want one", src.calls)
			}
		})
	}
	// A tag that claims more than the audio holds is not stripped, and a tiny
	// input is read whole.
	short := append([]byte("ab"), apeBlockBytes(1<<20, 0)...)
	if got := audioEnd(&countAt{data: short}, int64(len(short)), 0); got != int64(len(short)) {
		t.Errorf("oversized APE tag: audio ends at %d", got)
	}
	if got := audioEnd(&countAt{}, 0, 0); got != 0 {
		t.Errorf("empty input: %d", got)
	}
}
