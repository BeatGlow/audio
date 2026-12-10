package dts_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/dts"
	_ "github.com/BeatGlow/audio/media/container/dts"
)

const (
	refDir  = "../../../internal/dts/testdata/"
	ownDir  = "testdata/"
	hdChunk = 16
)

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// units splits an elementary stream into access units with the codec
// package's own parser, independently of the container.
func units(t testing.TB, data []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) != 0 {
		n, _, err := dts.UnitSize(data, true)
		if err != nil {
			t.Fatalf("%d bytes from the end: %v", len(data), err)
		}
		out = append(out, data[:n])
		data = data[n:]
	}
	return out
}

// chunk is one DTS-HD file chunk.
func chunk(name string, payload []byte) []byte {
	out := make([]byte, 0, hdChunk+len(payload))
	out = append(out, name...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(payload)))
	return append(out, payload...)
}

// audioHeader is an AUPR-HDR payload.
func audioHeader(rate int, frames uint32, perFrame uint16, original uint64, mask, padding uint16) []byte {
	p := []byte{0, 0, 0, byte(rate >> 16), byte(rate >> 8), byte(rate)}
	p = binary.BigEndian.AppendUint32(p, frames)
	p = binary.BigEndian.AppendUint16(p, perFrame)
	p = binary.BigEndian.AppendUint32(p, uint32(original>>8))
	p = append(p, byte(original))
	p = binary.BigEndian.AppendUint16(p, mask)
	return binary.BigEndian.AppendUint16(p, padding)
}

// dtshd wraps a stream in a DTS-HD file with the chunks real files carry.
func dtshd(stream, aupr []byte, after ...byte) []byte {
	out := chunk("DTSHDHDR", []byte{0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	out = append(out, chunk("FILEINFO", []byte("encoder text\x00"))...)
	if aupr != nil {
		out = append(out, chunk("AUPR-HDR", aupr)...)
	}
	out = append(out, chunk("BUILDVER", []byte("build 1\x00"))...)
	out = append(out, chunk("STRMDATA", stream)...)
	return append(out, after...)
}

type decoded[T audio.Sample] struct {
	format  audio.Format
	count   int64
	known   bool
	pcm     [][]T
	end     error
	reader  media.Reader[T]
	openErr error
}

func decode[T audio.Sample](t testing.TB, data []byte, forwardOnly bool) decoded[T] {
	t.Helper()
	var r io.Reader = bytes.NewReader(data)
	if forwardOnly {
		r = onlyReader{r}
	}
	rd, err := media.NewReader[T](t.Context(), r)
	if err != nil {
		return decoded[T]{openErr: err}
	}
	t.Cleanup(func() { _ = rd.Close() })
	out := decoded[T]{reader: rd, format: rd.PCMFormat()}
	if c, ok := any(rd).(audio.FrameCounter); ok {
		out.count, out.known = c.FrameCount()
	}
	out.pcm = make([][]T, len(out.format.Layout))
	buf := make(audio.Buffer[T], len(out.pcm))
	for ch := range buf {
		buf[ch] = make([]T, 701)
	}
	for {
		n, err := rd.ReadFrames(buf)
		for ch := range out.pcm {
			out.pcm[ch] = append(out.pcm[ch], buf[ch][:n]...)
		}
		if err != nil {
			out.end = err
			return out
		}
	}
}

func frames[T audio.Sample](pcm [][]T) int {
	if len(pcm) == 0 {
		return 0
	}
	return len(pcm[0])
}

func samePCM[T audio.Sample](a, b [][]T) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if math.Float64bits(float64(a[ch][i])) != math.Float64bits(float64(b[ch][i])) {
				return false
			}
		}
	}
	return true
}

func isUnsupported(err error) bool {
	return errors.Is(err, media.ErrUnsupported)
}

var _ = context.Canceled

// scan gives the samples one unit lasts.
func scan(unit []byte) (int, error) {
	u, err := dts.ScanUnit(unit)
	return u.Samples, err
}
