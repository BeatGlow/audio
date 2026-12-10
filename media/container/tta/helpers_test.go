package tta_test

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/tta"
	_ "github.com/BeatGlow/audio/media/container/matroska"
	_ "github.com/BeatGlow/audio/media/container/tta"
)

const fixtureDir = "../../../testdata/tta/"

// fixtureHashes reads the SHA-256 of each fixture's PCM, from FFmpeg's
// decoder, in the sample width of the file.
func fixtureHashes(t testing.TB) (names []string, sums map[string]string) {
	t.Helper()
	f, err := os.Open(fixtureDir + "pcm.sha256")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sums = map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		if fields := strings.Fields(s.Text()); len(fields) == 2 {
			name := strings.TrimSuffix(fields[1], ".pcm")
			sums[name] = fields[0]
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, sums
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

// planes reads everything a reader gives.
func planes(t testing.TB, r io.Reader) (audio.Format, [][]int32, error) {
	t.Helper()
	rd, err := media.NewReader[int32](t.Context(), r)
	if err != nil {
		return audio.Format{}, nil, err
	}
	defer func() { _ = rd.Close() }()
	f := rd.PCMFormat()
	out := make([][]int32, len(f.Layout))
	buf := make(audio.Buffer[int32], len(out))
	for c := range buf {
		buf[c] = make([]int32, 777)
	}
	for {
		n, err := rd.ReadFrames(buf)
		for c := range out {
			out[c] = append(out[c], buf[c][:n]...)
		}
		if errors.Is(err, io.EOF) {
			return f, out, nil
		}
		if err != nil {
			return f, out, err
		}
	}
}

// pcmHash packs planes as FFmpeg's raw PCM and hashes them.
func pcmHash(p [][]int32, bits int) string {
	sum := sha256.New()
	var frame []byte
	for i := range p[0] {
		frame = frame[:0]
		for c := range p {
			v := p[c][i]
			switch bits {
			case 8:
				frame = append(frame, byte(v+128))
			case 16:
				frame = append(frame, byte(v), byte(v>>8))
			default:
				frame = append(frame, byte(v), byte(v>>8), byte(v>>16))
			}
		}
		sum.Write(frame)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func equalPlanes(a, b [][]int32) bool {
	if len(a) != len(b) {
		return false
	}
	for c := range a {
		if !bytes.Equal(int32Bytes(a[c]), int32Bytes(b[c])) {
			return false
		}
	}
	return true
}

func int32Bytes(v []int32) []byte {
	out := make([]byte, 0, 4*len(v))
	for _, x := range v {
		out = append(out, byte(x), byte(x>>8), byte(x>>16), byte(x>>24))
	}
	return out
}

func sumHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
